package docker

import (
	"net"
	"net/netip"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/auron-labs/dnsync/internal/contracts"
	containertypes "github.com/moby/moby/api/types/container"
)

func deriveDesiredRecords(provider contracts.ProviderRef, defaultTarget, baseDomain string, container containertypes.Summary) []contracts.DesiredRecord {
	records, _, _ := deriveDesiredSnapshotDetailed(provider, defaultTarget, baseDomain, container, nil)
	return records
}

type derivationDiagnostic struct {
	alias    string
	hostname string
	reason   string
	hint     string
}

func deriveDesiredRecordsDetailed(provider contracts.ProviderRef, defaultTarget, baseDomain string, container containertypes.Summary) ([]contracts.DesiredRecord, []derivationDiagnostic) {
	records, _, diagnostics := deriveDesiredSnapshotDetailed(provider, defaultTarget, baseDomain, container, nil)
	return records, diagnostics
}

// local lists the networks dnsync itself is on; see localNetworks.
func deriveDesiredSnapshotDetailed(provider contracts.ProviderRef, defaultTarget, baseDomain string, container containertypes.Summary, local []netip.Prefix) ([]contracts.DesiredRecord, []contracts.DesiredTunnelRoute, []derivationDiagnostic) {
	if isExcluded(container.Labels) {
		return nil, nil, []derivationDiagnostic{{
			reason: "proxy.exclude",
			hint:   "remove proxy.exclude, or set it to healthcheck or false, to let this container publish DNS records",
		}}
	}

	tunnelEnabled, tunnelInvalid := tunnelLabel(container.Labels)
	only, except := splitLabelList(container.Labels["dnsync.only"]), splitLabelList(container.Labels["dnsync.except"])

	diagnostics := make([]derivationDiagnostic, 0, 2)
	if tunnelInvalid {
		diagnostics = append(diagnostics, derivationDiagnostic{
			reason: "invalid dnsync.cloudflare.tunnel",
			hint:   "set dnsync.cloudflare.tunnel=true to enable Cloudflare Tunnel routing",
		})
	}

	aliases := collectAliases(container)
	if len(aliases) == 0 {
		return nil, nil, []derivationDiagnostic{{
			reason: "no alias",
			hint:   "set proxy.aliases, or add a proxy.<alias>.<field> label",
		}}
	}

	answer := normalizeAnswerTarget(defaultTarget)

	source := contracts.SourceObjectRef{
		Provider:    provider,
		ID:          strings.TrimSpace(container.ID),
		DisplayName: containerDisplayName(container),
	}

	records := make([]contracts.DesiredRecord, 0, len(aliases))
	routes := make([]contracts.DesiredTunnelRoute, 0, len(aliases))
	for _, alias := range aliases {
		aliasName := alias.name
		hostname := qualifyHostname(aliasName, baseDomain)
		if hostname == "" {
			diagnostics = append(diagnostics, derivationDiagnostic{
				alias:  aliasName,
				reason: "invalid/empty hostname",
				hint:   "set proxy.aliases to a valid hostname value",
			})
			continue
		}

		if tunnelEnabled {
			service, reason := tunnelService(container, alias, local)
			if reason != "" {
				diagnostics = append(diagnostics, derivationDiagnostic{alias: aliasName, hostname: hostname, reason: reason, hint: "set a numeric proxy port from 1 through 65535 and attach the container to a network with an IP endpoint"})
			}
			if service != "" {
				routes = append(routes, contracts.DesiredTunnelRoute{
					Hostname: hostname,
					Service:  service,
					Source:   source,
					Output:   "cloudflare",
				})
			}
		}

		target := explicitHostOverride(container.Labels, aliasName, alias.position)
		if target == "" {
			target = answer
		}
		if target == "" {
			diagnostics = append(diagnostics, derivationDiagnostic{
				alias:    aliasName,
				hostname: hostname,
				reason:   "empty_answer_target",
				hint:     "set sources[].host_ip or proxy.*.host / proxy.<alias>.host",
			})
			continue
		}

		records = append(records, contracts.DesiredRecord{
			Hostname: hostname,
			Answer:   normalizeAnswerTarget(target),
			Source:   source,
			Only:     only,
			Except:   except,
		})
	}

	sort.Slice(records, func(i, j int) bool {
		return desiredRecordLess(records[i], records[j])
	})

	sort.Slice(routes, func(i, j int) bool {
		left := routes[i]
		right := routes[j]
		return left.Hostname+"|"+left.Service+"|"+left.Source.ID < right.Hostname+"|"+right.Service+"|"+right.Source.ID
	})

	return records, routes, diagnostics
}

// tunnelService picks the address the connector uses for a container:
// preferably one on a network dnsync is also on, then IPv4, then by network
// name.
func tunnelService(container containertypes.Summary, alias aliasRef, local []netip.Prefix) (string, string) {
	port := portForAlias(container.Labels, alias.name, alias.position)
	portNumber, err := strconv.Atoi(port)
	if err != nil || portNumber < 1 || portNumber > 65535 {
		return "", "invalid tunnel port"
	}
	if container.NetworkSettings == nil {
		return "", "missing container network endpoint"
	}

	type endpoint struct {
		name    string
		address netip.Addr
	}
	endpoints := make([]endpoint, 0, len(container.NetworkSettings.Networks))
	for name, settings := range container.NetworkSettings.Networks {
		if settings == nil || !settings.IPAddress.IsValid() {
			continue
		}
		endpoints = append(endpoints, endpoint{name: name, address: settings.IPAddress})
	}
	if len(endpoints) == 0 {
		return "", "missing container network endpoint"
	}
	reachable := func(address netip.Addr) bool {
		return slices.ContainsFunc(local, func(prefix netip.Prefix) bool { return prefix.Contains(address) })
	}
	sort.Slice(endpoints, func(i, j int) bool {
		left, right := endpoints[i], endpoints[j]
		if leftLocal, rightLocal := reachable(left.address), reachable(right.address); leftLocal != rightLocal {
			return leftLocal
		}
		if left.address.Is4() != right.address.Is4() {
			return left.address.Is4()
		}
		return left.name < right.name
	})

	return "http://" + net.JoinHostPort(endpoints[0].address.String(), strconv.Itoa(portNumber)), ""
}

// localNetworks lists the networks dnsync's own interfaces are on. The tunnel
// connector runs inside dnsync, so it reaches containers directly only on
// these. Without interface addresses, endpoints keep their usual order.
func localNetworks() []netip.Prefix {
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		return nil
	}
	prefixes := make([]netip.Prefix, 0, len(addrs))
	for _, addr := range addrs {
		ipNet, ok := addr.(*net.IPNet)
		if !ok {
			continue
		}
		ip, ok := netip.AddrFromSlice(ipNet.IP)
		if !ok {
			continue
		}
		ones, _ := ipNet.Mask.Size()
		prefixes = append(prefixes, netip.PrefixFrom(ip.Unmap(), ones).Masked())
	}
	return prefixes
}

func tunnelLabel(labels map[string]string) (enabled, invalid bool) {
	value := strings.TrimSpace(labels["dnsync.cloudflare.tunnel"])
	if value == "" {
		return false, false
	}
	if strings.EqualFold(value, "true") {
		return true, false
	}
	return false, true
}

func portForAlias(labels map[string]string, alias string, index int) string {
	if value := normalizePortValue(labels["proxy."+alias+".port"]); value != "" {
		return value
	}
	if index > 0 {
		if value := normalizePortValue(labels["proxy.#"+itoa(index)+".port"]); value != "" {
			return value
		}
	}
	return normalizePortValue(labels["proxy.*.port"])
}

func qualifyHostname(hostname, baseDomain string) string {
	hostname = normalizeName(hostname)
	if hostname == "" {
		return ""
	}
	if strings.Contains(hostname, ".") {
		return hostname
	}

	baseDomain = normalizeName(baseDomain)
	if baseDomain == "" || hostname == baseDomain || strings.HasSuffix(hostname, "."+baseDomain) {
		return hostname
	}

	return hostname + "." + baseDomain
}

type aliasRef struct {
	name     string
	position int
}

func collectAliases(container containertypes.Summary) []aliasRef {
	labels := container.Labels
	ordered := make([]aliasRef, 0)
	seen := make(map[string]struct{})

	for i, alias := range strings.Split(labels["proxy.aliases"], ",") {
		alias = normalizeName(alias)
		if alias == "" {
			continue
		}
		if _, ok := seen[alias]; ok {
			continue
		}
		seen[alias] = struct{}{}
		ordered = append(ordered, aliasRef{name: alias, position: i + 1})
	}

	discovered := make([]string, 0)
	for key := range labels {
		alias, ok := namedAliasFromLabel(key)
		if !ok {
			continue
		}
		if _, exists := seen[alias]; exists {
			continue
		}
		seen[alias] = struct{}{}
		discovered = append(discovered, alias)
	}
	sort.Strings(discovered)
	for _, alias := range discovered {
		ordered = append(ordered, aliasRef{name: alias})
	}

	// GoDoxy applies proxy.*.<field> and proxy.#1.<field> to the container name when no alias is set.
	if len(ordered) == 0 && hasWildcardOrIndexedLabel(labels) {
		fallback := normalizeName(containerDisplayName(container))
		if fallback != "" {
			ordered = append(ordered, aliasRef{name: fallback, position: 1})
		}
	}

	return ordered
}

func explicitHostOverride(labels map[string]string, alias string, index int) string {
	if value := normalizeAnswerTarget(labels["proxy."+alias+".host"]); value != "" {
		return value
	}
	if index > 0 {
		if value := normalizeAnswerTarget(labels["proxy.#"+itoa(index)+".host"]); value != "" {
			return value
		}
		// proxy.hosts is GoDoxy's shortcut for proxy.#<n>.host, matched by position.
		if hosts := strings.Split(labels["proxy.hosts"], ","); index <= len(hosts) {
			if value := normalizeAnswerTarget(hosts[index-1]); value != "" {
				return value
			}
		}
	}
	return normalizeAnswerTarget(labels["proxy.*.host"])
}

func hasWildcardOrIndexedLabel(labels map[string]string) bool {
	for key, value := range labels {
		if (strings.HasPrefix(key, "proxy.*.") || strings.HasPrefix(key, "proxy.#")) && strings.TrimSpace(value) != "" {
			return true
		}
	}

	return false
}

// namedAliasFromLabel returns the alias in a proxy.<alias>.<field> label. Two-part
// keys such as proxy.aliases and proxy.exclude are container-wide, not aliases.
func namedAliasFromLabel(key string) (string, bool) {
	parts := strings.SplitN(key, ".", 3)
	if len(parts) != 3 || parts[0] != "proxy" || parts[2] == "" {
		return "", false
	}
	if parts[1] == "" || parts[1] == "*" || strings.HasPrefix(parts[1], "#") {
		return "", false
	}

	return normalizeName(parts[1]), true
}

// isExcluded follows GoDoxy: true, proxy and all exclude the container; healthcheck alone does not.
func isExcluded(labels map[string]string) bool {
	for _, value := range splitLabelList(labels["proxy.exclude"]) {
		if value == "true" || value == "proxy" || value == "all" {
			return true
		}
	}
	return false
}

// splitLabelList parses a comma-separated list of output types.
func splitLabelList(value string) []string {
	var items []string
	for _, item := range strings.Split(value, ",") {
		if item = strings.TrimSpace(strings.ToLower(item)); item != "" {
			items = append(items, item)
		}
	}
	return items
}

func containerDisplayName(container containertypes.Summary) string {
	for _, name := range container.Names {
		trimmed := strings.TrimSpace(strings.TrimPrefix(name, "/"))
		if trimmed != "" {
			return trimmed
		}
	}

	return strings.TrimSpace(container.ID)
}

func isLocalEndpoint(endpoint string) bool {
	return strings.HasPrefix(endpoint, "unix://") || strings.HasPrefix(endpoint, "npipe://") || endpoint == ""
}

func endpointHost(endpoint string) string {
	parsed, err := url.Parse(endpoint)
	if err != nil {
		return ""
	}

	return normalizeAnswerTarget(parsed.Hostname())
}

func desiredRecordLess(left, right contracts.DesiredRecord) bool {
	leftKey := left.Hostname + "|" + left.Answer + "|" + left.Source.ID
	rightKey := right.Hostname + "|" + right.Answer + "|" + right.Source.ID
	return leftKey < rightKey
}

func normalizeName(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	return strings.TrimSuffix(value, ".")
}

func normalizeAnswerTarget(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	return strings.TrimSuffix(value, ".")
}

func normalizePortValue(value string) string {
	return strings.TrimSpace(value)
}

func itoa(value int) string {
	return strconv.Itoa(value)
}
