package docker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path"
	"slices"
	"strings"

	"github.com/auron-labs/dnsync/internal/config"
	"github.com/auron-labs/dnsync/internal/contracts"
	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/events"
	mobyclient "github.com/moby/moby/client"
)

type apiClient interface {
	Close() error
	DaemonHost() string
	ContainerList(context.Context, mobyclient.ContainerListOptions) (mobyclient.ContainerListResult, error)
	Events(context.Context, mobyclient.EventsListOptions) mobyclient.EventsResult
}

type Provider struct {
	ref                     contracts.ProviderRef
	endpoint                string
	defaultHost             string
	baseDomain              string
	excludedComposeProjects map[string]struct{}
	includeComposeFiles     []string
	excludeComposeFiles     []string
	client                  apiClient
	logger                  *slog.Logger
}

func New(cfg config.SourceConfig, logger *slog.Logger) (*Provider, error) {
	cli, err := mobyclient.New(mobyclient.WithHost(cfg.Endpoint))
	if err != nil {
		return nil, fmt.Errorf("create docker client: %w", err)
	}

	return &Provider{
		ref: contracts.ProviderRef{
			Type: cfg.Type,
			Name: cfg.Name,
		},
		endpoint:                cfg.Endpoint,
		defaultHost:             defaultAnswerTarget(cfg),
		baseDomain:              normalizeName(cfg.BaseDomain),
		excludedComposeProjects: composeProjectSet(cfg.ExcludeComposeProjects),
		includeComposeFiles:     cleanComposePaths(cfg.IncludeComposeFiles),
		excludeComposeFiles:     cleanComposePaths(cfg.ExcludeComposeFiles),
		client:                  cli,
		logger:                  logger,
	}, nil
}

func (p *Provider) Provider() contracts.ProviderRef {
	return p.ref
}

func (p *Provider) Endpoint() string {
	return p.endpoint
}

func (p *Provider) ClientHost() string {
	if p.client == nil {
		return ""
	}

	return p.client.DaemonHost()
}

func (p *Provider) ListDesired(ctx context.Context) (contracts.DesiredSnapshot, error) {
	result, err := p.client.ContainerList(ctx, mobyclient.ContainerListOptions{})
	if err != nil {
		requestErr := fmt.Errorf("list containers: %w", err)
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return contracts.DesiredSnapshot{}, requestErr
		}
		return contracts.DesiredSnapshot{}, temporaryError{err: requestErr}
	}

	logDockerTrace(ctx, p.logger, "listed docker containers for desired record derivation",
		"provider", providerKey(p.ref),
	)

	local := localNetworks()
	desired := contracts.DesiredSnapshot{}
	for _, container := range result.Items {
		if container.State != containertypes.StateRunning {
			logDockerTrace(ctx, p.logger, "skipped non-running docker container during desired record derivation",
				"provider", providerKey(p.ref),
				"container_id", strings.TrimSpace(container.ID),
				"display_name", containerDisplayName(container),
			)
			continue
		}
		if p.isExcludedComposeProject(container) {
			logDockerTrace(ctx, p.logger, "skipped container from excluded Docker Compose project",
				"provider", providerKey(p.ref),
				"container_id", strings.TrimSpace(container.ID),
				"display_name", containerDisplayName(container),
				"compose_project", strings.TrimSpace(container.Labels[composeProjectLabel]),
			)
			continue
		}
		if reason := p.composeFileSkipReason(container); reason != "" {
			logDockerTrace(ctx, p.logger, "skipped container by Docker Compose file path",
				"provider", providerKey(p.ref),
				"container_id", strings.TrimSpace(container.ID),
				"display_name", containerDisplayName(container),
				"reason", reason,
				"compose_files", container.Labels[composeConfigFilesLabel],
			)
			continue
		}

		records, routes, diagnostics := deriveDesiredSnapshotDetailed(p.ref, p.defaultHost, p.baseDomain, container, local)
		for _, diagnostic := range diagnostics {
			args := []any{
				"provider", providerKey(p.ref),
				"container_id", strings.TrimSpace(container.ID),
				"display_name", containerDisplayName(container),
				"reason", diagnostic.reason,
			}
			if diagnostic.alias != "" {
				args = append(args, "alias", diagnostic.alias)
			}
			if diagnostic.hostname != "" {
				args = append(args, "hostname", diagnostic.hostname)
			}
			if diagnostic.hint != "" {
				args = append(args, "hint", diagnostic.hint)
			}
			logDockerDebug(ctx, p.logger, "skipped docker DNS record derivation", args...)
			if diagnostic.reason == "invalid tunnel port" || diagnostic.reason == "missing container network endpoint" {
				return contracts.DesiredSnapshot{}, fmt.Errorf("container %s tunnel derivation failed: %s", containerDisplayName(container), diagnostic.reason)
			}
		}

		logDockerTrace(ctx, p.logger, "derived desired records from docker container",
			"provider", providerKey(p.ref),
			"container_id", strings.TrimSpace(container.ID),
			"display_name", containerDisplayName(container),
		)

		desired.Records = append(desired.Records, records...)
		desired.TunnelRoutes = append(desired.TunnelRoutes, routes...)
	}

	return desired.Sorted(), nil
}

const composeProjectLabel = "com.docker.compose.project"

func composeProjectSet(projects []string) map[string]struct{} {
	if len(projects) == 0 {
		return nil
	}

	result := make(map[string]struct{}, len(projects))
	for _, project := range projects {
		project = normalizeName(project)
		if project != "" {
			result[project] = struct{}{}
		}
	}
	return result
}

func (p *Provider) isExcludedComposeProject(container containertypes.Summary) bool {
	project := normalizeName(container.Labels[composeProjectLabel])
	if project == "" {
		return false
	}

	_, excluded := p.excludedComposeProjects[project]
	return excluded
}

const composeConfigFilesLabel = "com.docker.compose.project.config_files"

func cleanComposePaths(paths []string) []string {
	result := make([]string, 0, len(paths))
	for _, p := range paths {
		if p = strings.TrimSpace(p); p != "" {
			result = append(result, path.Clean(p))
		}
	}
	return result
}

// composeFileSkipReason reports why the container's Compose files rule it
// out, or "" when it is eligible. A prefix matches whole path segments, so
// /opt/git covers /opt/git/app/compose.yaml but not /opt/github/compose.yaml.
// Exclusion wins over inclusion. Containers outside Compose have no files and
// never match an include prefix.
func (p *Provider) composeFileSkipReason(container containertypes.Summary) string {
	if len(p.includeComposeFiles) == 0 && len(p.excludeComposeFiles) == 0 {
		return ""
	}

	var files []string
	for _, f := range strings.Split(container.Labels[composeConfigFilesLabel], ",") {
		if f = strings.TrimSpace(f); f != "" {
			files = append(files, path.Clean(f))
		}
	}

	matches := func(prefixes []string) bool {
		return slices.ContainsFunc(files, func(file string) bool {
			return slices.ContainsFunc(prefixes, func(prefix string) bool {
				return file == prefix || strings.HasPrefix(file, strings.TrimSuffix(prefix, "/")+"/")
			})
		})
	}

	if matches(p.excludeComposeFiles) {
		return "exclude_compose_files"
	}
	if len(p.includeComposeFiles) > 0 && !matches(p.includeComposeFiles) {
		return "not in include_compose_files"
	}
	return ""
}

const dockerTraceLevel slog.Level = slog.LevelDebug - 4

func providerKey(provider contracts.ProviderRef) string {
	return provider.Type + "/" + provider.Name
}

func logDockerDebug(ctx context.Context, logger *slog.Logger, msg string, args ...any) {
	if logger == nil || !logger.Enabled(ctx, slog.LevelDebug) {
		return
	}
	logger.DebugContext(ctx, msg, args...)
}

func logDockerTrace(ctx context.Context, logger *slog.Logger, msg string, args ...any) {
	if logger == nil || !logger.Enabled(ctx, dockerTraceLevel) {
		return
	}
	logger.Log(ctx, dockerTraceLevel, msg, args...)
}

func defaultAnswerTarget(cfg config.SourceConfig) string {
	if hostIP := normalizeAnswerTarget(cfg.HostIP); hostIP != "" {
		return hostIP
	}

	if isLocalEndpoint(cfg.Endpoint) {
		return ""
	}

	return endpointHost(cfg.Endpoint)
}

type temporaryError struct {
	err error
}

func (e temporaryError) Error() string {
	return e.err.Error()
}

func (e temporaryError) Unwrap() error {
	return e.err
}

func (e temporaryError) Temporary() bool {
	return true
}

func (p *Provider) Watch(ctx context.Context) contracts.SourceWatch {
	hints := make(chan struct{}, 1)
	errCh := make(chan error, 1)

	go func() {
		defer close(hints)
		defer close(errCh)

		stream := p.client.Events(ctx, mobyclient.EventsListOptions{})
		for stream.Messages != nil || stream.Err != nil {
			select {
			case <-ctx.Done():
				return
			case event, ok := <-stream.Messages:
				if !ok {
					stream.Messages = nil
					if stream.Err == nil && ctx.Err() == nil {
						errCh <- errors.New("docker event stream ended")
						return
					}
					continue
				}
				if !shouldTriggerWatchHint(event) {
					continue
				}
				select {
				case hints <- struct{}{}:
				default:
				}
			case err, ok := <-stream.Err:
				if !ok {
					stream.Err = nil
					if stream.Messages == nil && ctx.Err() == nil {
						errCh <- errors.New("docker event stream ended")
						return
					}
					continue
				}
				if err == nil || errors.Is(err, context.Canceled) {
					return
				}
				if errors.Is(err, io.EOF) {
					err = fmt.Errorf("docker event stream ended: %w", err)
				}
				errCh <- err
				return
			}
		}
	}()

	return contracts.SourceWatch{Hints: hints, Err: errCh}
}

func shouldTriggerWatchHint(event events.Message) bool {
	switch event.Type {
	case events.ContainerEventType:
		return shouldTriggerContainerWatchHint(event.Action, event.Actor.Attributes)
	case events.NetworkEventType:
		return shouldTriggerNetworkWatchHint(event.Action, event.Actor.Attributes)
	default:
		return false
	}
}

func shouldTriggerNetworkWatchHint(action events.Action, attributes map[string]string) bool {
	switch action {
	case "connect", "disconnect":
		// Docker network events do not include the container labels we need for a
		// label-aware filter. We intentionally treat any container attach/detach as
		// a broad reconcile hint and rely on runtime debounce to coalesce bursts.
		return attributes["type"] == "container" && attributes["container"] != ""
	default:
		return false
	}
}

func shouldTriggerContainerWatchHint(action events.Action, labels map[string]string) bool {
	switch action {
	case "create", "start", "stop", "die", "destroy", "rename", "update":
		return hasRelevantWatchLabels(labels)
	default:
		return false
	}
}

func hasRelevantWatchLabels(labels map[string]string) bool {
	if len(labels) == 0 || isExcluded(labels) {
		return false
	}

	for _, alias := range strings.Split(labels["proxy.aliases"], ",") {
		if normalizeName(alias) != "" {
			return true
		}
	}

	for key := range labels {
		if _, ok := namedAliasFromLabel(key); ok {
			return true
		}
	}

	return hasWildcardOrIndexedLabel(labels)
}
