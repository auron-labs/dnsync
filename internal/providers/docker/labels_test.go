package docker

import (
	"net/netip"
	"reflect"
	"strings"
	"testing"

	"github.com/auron-labs/dnsync/internal/contracts"
	containertypes "github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
)

func TestDockerLabelsSubset(t *testing.T) {
	t.Parallel()

	provider := contracts.ProviderRef{Type: "docker", Name: "local"}

	tests := []struct {
		name          string
		defaultTarget string
		container     containertypes.Summary
		want          []contracts.DesiredRecord
	}{
		{
			name:          "omits local records without a derived target",
			defaultTarget: "",
			container: containerSummary("ctr-local-no-ip", "/edge", map[string]string{
				"proxy.aliases":   "edge",
				"proxy.edge.port": "8080",
			}, "running", "172.18.0.10"),
			want: nil,
		},
		{
			name:          "keeps explicit host overrides when the default target is unavailable",
			defaultTarget: "",
			container: containerSummary("ctr-local-host", "/edge", map[string]string{
				"proxy.aliases":   "edge",
				"proxy.edge.port": "8080",
				"proxy.edge.host": "edge.internal",
			}, "running", ""),
			want: []contracts.DesiredRecord{{
				Hostname: "edge",
				Answer:   "edge.internal",
				Source:   contracts.SourceObjectRef{Provider: provider, ID: "ctr-local-host", DisplayName: "edge"},
			}},
		},
		{
			name:          "falls back to configured default target when aliases are absent",
			defaultTarget: "edge.example",
			container: containerSummary("ctr-1", "/app", map[string]string{
				"proxy.*.port": "8080",
			}, "running", "172.18.0.10"),
			want: []contracts.DesiredRecord{{
				Hostname: "app",
				Answer:   "edge.example",
				Source:   contracts.SourceObjectRef{Provider: provider, ID: "ctr-1", DisplayName: "app"},
			}},
		},
		{
			name:          "keeps explicit overrides and omits local aliases without a host target",
			defaultTarget: "",
			container: containerSummary("ctr-2", "/svc", map[string]string{
				"proxy.aliases": "api, admin",
				"proxy.#1.port": "8080",
				"proxy.#2.port": "9090",
				"proxy.#2.host": "admin.internal",
			}, "running", "172.18.0.20"),
			want: []contracts.DesiredRecord{
				{Hostname: "admin", Answer: "admin.internal", Source: contracts.SourceObjectRef{Provider: provider, ID: "ctr-2", DisplayName: "svc"}},
			},
		},
		{
			name:          "preserves original alias positions for indexed host overrides after filtering",
			defaultTarget: "",
			container: containerSummary("ctr-2b", "/svc", map[string]string{
				"proxy.aliases": "skip, admin",
				"proxy.#2.port": "9090",
				"proxy.#2.host": "admin.internal",
			}, "running", "172.18.0.21"),
			want: []contracts.DesiredRecord{
				{Hostname: "admin", Answer: "admin.internal", Source: contracts.SourceObjectRef{Provider: provider, ID: "ctr-2b", DisplayName: "svc"}},
			},
		},
		{
			name:          "supports named aliases with wildcard and explicit host precedence",
			defaultTarget: "docker.example",
			container: containerSummary("ctr-3", "/frontend", map[string]string{
				"proxy.app.port": "8080",
				"proxy.www.port": "8080",
				"proxy.*.host":   "shared.internal",
				"proxy.www.host": "www.internal",
			}, "running", "172.18.0.30"),
			want: []contracts.DesiredRecord{
				{Hostname: "app", Answer: "shared.internal", Source: contracts.SourceObjectRef{Provider: provider, ID: "ctr-3", DisplayName: "frontend"}},
				{Hostname: "www", Answer: "www.internal", Source: contracts.SourceObjectRef{Provider: provider, ID: "ctr-3", DisplayName: "frontend"}},
			},
		},
		{
			name:          "uses shared source host ip for unlabeled answers",
			defaultTarget: "192.168.1.50",
			container: containerSummary("ctr-4b", "/svc", map[string]string{
				"proxy.aliases": "app, admin",
				"proxy.#1.port": "8080",
				"proxy.#2.port": "9090",
			}, "running", "172.18.0.31"),
			want: []contracts.DesiredRecord{
				{Hostname: "admin", Answer: "192.168.1.50", Source: contracts.SourceObjectRef{Provider: provider, ID: "ctr-4b", DisplayName: "svc"}},
				{Hostname: "app", Answer: "192.168.1.50", Source: contracts.SourceObjectRef{Provider: provider, ID: "ctr-4b", DisplayName: "svc"}},
			},
		},
		{
			name:          "only and except lists are normalized",
			defaultTarget: "192.168.1.50",
			container: containerSummary("ctr-4c", "/svc", map[string]string{
				"dnsync.only":    " Cloudflare, adguard,",
				"dnsync.except":  "AdGuard",
				"proxy.aliases":  "app",
				"proxy.app.port": "8080",
			}, "running", "172.18.0.31"),
			want: []contracts.DesiredRecord{{
				Hostname: "app",
				Answer:   "192.168.1.50",
				Source:   contracts.SourceObjectRef{Provider: provider, ID: "ctr-4c", DisplayName: "svc"},
				Only:     []string{"cloudflare", "adguard"},
				Except:   []string{"adguard"},
			}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := deriveDesiredRecords(provider, tt.defaultTarget, "", tt.container)
			assertDesiredRecordsEqual(t, got, tt.want)
		})
	}
}

func TestDesiredRecordDerivation(t *testing.T) {
	t.Parallel()

	provider := contracts.ProviderRef{Type: "docker", Name: "local"}
	container := containerSummary("ctr-4", "/edge", map[string]string{
		"proxy.aliases":  "api, edge",
		"proxy.*.port":   "8080",
		"proxy.api.host": "api.internal",
	}, "running", "172.18.0.40")

	got := deriveDesiredRecords(provider, "edge.example", "", container)
	want := []contracts.DesiredRecord{
		{Hostname: "api", Answer: "api.internal", Source: contracts.SourceObjectRef{Provider: provider, ID: "ctr-4", DisplayName: "edge"}},
		{Hostname: "edge", Answer: "edge.example", Source: contracts.SourceObjectRef{Provider: provider, ID: "ctr-4", DisplayName: "edge"}},
	}

	assertDesiredRecordsEqual(t, got, want)
}

func TestDesiredRecordDerivationDetailedReportsSafeEmptyAnswerTargetDiagnostics(t *testing.T) {
	t.Parallel()

	provider := contracts.ProviderRef{Type: "docker", Name: "local"}
	container := containerSummary("ctr-diag", "/svc", map[string]string{
		"proxy.aliases":    "app, admin",
		"proxy.#1.port":    "8080",
		"proxy.#2.port":    "9090",
		"proxy.#2.host":    "admin.internal",
		"proxy.password":   "secret-password",
		"com.example.note": "map[should:not leak]",
	}, "running", "172.18.0.40")

	got, diagnostics := deriveDesiredRecordsDetailed(provider, "", "", container)
	want := []contracts.DesiredRecord{{
		Hostname: "admin",
		Answer:   "admin.internal",
		Source:   contracts.SourceObjectRef{Provider: provider, ID: "ctr-diag", DisplayName: "svc"},
	}}
	assertDesiredRecordsEqual(t, got, want)

	if len(diagnostics) != 1 {
		t.Fatalf("expected 1 diagnostic, got %d (%+v)", len(diagnostics), diagnostics)
	}
	if diagnostics[0] != (derivationDiagnostic{
		alias:    "app",
		hostname: "app",
		reason:   "empty_answer_target",
		hint:     "set sources[].host_ip or proxy.*.host / proxy.<alias>.host",
	}) {
		t.Fatalf("unexpected diagnostic: %+v", diagnostics[0])
	}

	joined := diagnostics[0].alias + diagnostics[0].hostname + diagnostics[0].reason + diagnostics[0].hint
	for _, unwanted := range []string{"secret-password", "map[should:not leak]", "proxy.aliases"} {
		if strings.Contains(joined, unwanted) {
			t.Fatalf("expected diagnostic to omit %q, got %+v", unwanted, diagnostics[0])
		}
	}
}

func TestTunnelRouteDerivationUsesIPv4(t *testing.T) {
	t.Parallel()

	provider := contracts.ProviderRef{Type: "docker", Name: "local"}
	container := containertypes.Summary{
		ID:    "ctr-tunnel",
		Names: []string{"/web"},
		State: containertypes.StateRunning,
		Labels: map[string]string{
			"dnsync.cloudflare.tunnel": "TrUe",
			"proxy.aliases":            "app",
			"proxy.app.port":           "8080",
		},
		NetworkSettings: &containertypes.NetworkSettingsSummary{Networks: map[string]*network.EndpointSettings{
			"z-network": {NetworkID: "network-v6", IPAddress: netip.MustParseAddr("2001:db8::10")},
			"a-network": {NetworkID: "network-v4", IPAddress: netip.MustParseAddr("10.0.0.10")},
		}},
	}

	records, routes, diagnostics := deriveDesiredSnapshotDetailed(provider, "192.168.1.50", "example.test", container, nil)
	if len(records) != 1 {
		t.Fatalf("expected one ordinary record, got %+v", records)
	}
	if len(diagnostics) != 0 {
		t.Fatalf("expected no tunnel diagnostics, got %+v", diagnostics)
	}
	if len(routes) != 1 {
		t.Fatalf("expected one tunnel route, got %+v", routes)
	}
	if routes[0].Service != "http://10.0.0.10:8080" {
		t.Fatalf("expected deterministic IPv4 service, got %+v", routes[0])
	}
}

func TestTunnelRouteDerivationPrefersNetworkSharedWithDnsync(t *testing.T) {
	t.Parallel()

	container := containertypes.Summary{
		ID:     "ctr-tunnel",
		Names:  []string{"/web"},
		State:  containertypes.StateRunning,
		Labels: map[string]string{"dnsync.cloudflare.tunnel": "true", "proxy.aliases": "app", "proxy.app.port": "8080"},
		NetworkSettings: &containertypes.NetworkSettingsSummary{Networks: map[string]*network.EndpointSettings{
			"app_default": {NetworkID: "app", IPAddress: netip.MustParseAddr("172.18.0.5")},
			"proxy":       {NetworkID: "proxy", IPAddress: netip.MustParseAddr("172.20.0.7")},
		}},
	}
	local := []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("172.20.0.0/16")}

	_, routes, _ := deriveDesiredSnapshotDetailed(contracts.ProviderRef{Type: "docker", Name: "local"}, "", "example.test", container, local)
	if len(routes) != 1 || routes[0].Service != "http://172.20.0.7:8080" {
		t.Fatalf("expected the route to use the network dnsync is on, got %+v", routes)
	}
}

func TestTunnelRouteDerivationRejectsInvalidPort(t *testing.T) {
	t.Parallel()

	container := containerSummary("ctr-invalid-tunnel", "/web", map[string]string{
		"dnsync.cloudflare.tunnel": "true",
		"proxy.aliases":            "app",
		"proxy.app.port":           "65536",
	}, "running", "10.0.0.10")
	_, routes, diagnostics := deriveDesiredSnapshotDetailed(contracts.ProviderRef{Type: "docker", Name: "local"}, "192.168.1.50", "", container, nil)
	if len(routes) != 0 {
		t.Fatalf("expected invalid tunnel port to produce no route, got %+v", routes)
	}
	if len(diagnostics) != 1 || diagnostics[0].reason != "invalid tunnel port" {
		t.Fatalf("expected invalid port diagnostic, got %+v", diagnostics)
	}
}

func TestExcludedContainersProduceNoDesiredRecords(t *testing.T) {
	t.Parallel()

	provider := contracts.ProviderRef{Type: "docker", Name: "local"}
	container := containerSummary("ctr-5", "/db", map[string]string{
		"proxy.exclude": "true",
		"proxy.aliases": "db",
		"proxy.db.port": "5432",
	}, "running", "172.18.0.50")

	got := deriveDesiredRecords(provider, "", "", container)
	if len(got) != 0 {
		t.Fatalf("expected no desired records, got %+v", got)
	}
}

func TestGoDoxyLabelCompatibility(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		labels map[string]string
		want   map[string]string // hostname -> answer
	}{
		{
			name:   "aliases need no port label",
			labels: map[string]string{"proxy.aliases": "api, admin"},
			want:   map[string]string{"api": "192.168.1.50", "admin": "192.168.1.50"},
		},
		{
			name:   "any proxy.<alias>.<field> label defines an alias",
			labels: map[string]string{"proxy.api.host": "10.0.0.5", "proxy.web.homepage.show": "false"},
			want:   map[string]string{"api": "10.0.0.5", "web": "192.168.1.50"},
		},
		{
			name:   "proxy.hosts maps hosts to aliases by position",
			labels: map[string]string{"proxy.aliases": "api,admin,web", "proxy.hosts": "10.0.0.5,,10.0.0.7"},
			want:   map[string]string{"api": "10.0.0.5", "admin": "192.168.1.50", "web": "10.0.0.7"},
		},
		{
			name:   "wildcard label falls back to the container name",
			labels: map[string]string{"proxy.*.healthcheck.path": "/ping", "proxy.#1.host": "10.0.0.9"},
			want:   map[string]string{"svc": "10.0.0.9"},
		},
		{
			name:   "container-wide labels alone define no alias",
			labels: map[string]string{"proxy.exclude": "false", "proxy.network": "web"},
			want:   map[string]string{},
		},
		{
			name:   "exclude healthcheck keeps dns",
			labels: map[string]string{"proxy.exclude": "healthcheck", "proxy.aliases": "api"},
			want:   map[string]string{"api": "192.168.1.50"},
		},
		{
			name:   "exclude proxy drops dns",
			labels: map[string]string{"proxy.exclude": "healthcheck, proxy", "proxy.aliases": "api"},
			want:   map[string]string{},
		},
		{
			name:   "exclude all drops dns",
			labels: map[string]string{"proxy.exclude": "ALL", "proxy.aliases": "api"},
			want:   map[string]string{},
		},
	}

	provider := contracts.ProviderRef{Type: "docker", Name: "local"}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := make(map[string]string)
			for _, record := range deriveDesiredRecords(provider, "192.168.1.50", "", containerSummary("ctr-6", "/svc", tt.labels, "running", "172.18.0.60")) {
				got[record.Hostname] = record.Answer
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}
}

func TestDesiredRecordDerivationAppendsBaseDomain(t *testing.T) {
	t.Parallel()

	provider := contracts.ProviderRef{Type: "docker", Name: "local"}
	container := containerSummary("ctr-7", "/edge", map[string]string{
		"proxy.aliases":  "api, app.example.com",
		"proxy.*.port":   "8080",
		"proxy.api.host": "api.internal",
	}, "running", "172.18.0.40")

	got := deriveDesiredRecords(provider, "edge.example", "bar.bz", container)
	want := []contracts.DesiredRecord{
		{Hostname: "api.bar.bz", Answer: "api.internal", Source: contracts.SourceObjectRef{Provider: provider, ID: "ctr-7", DisplayName: "edge"}},
		{Hostname: "app.example.com", Answer: "edge.example", Source: contracts.SourceObjectRef{Provider: provider, ID: "ctr-7", DisplayName: "edge"}},
	}

	assertDesiredRecordsEqual(t, got, want)
}

func containerSummary(id, name string, labels map[string]string, state containertypes.ContainerState, ip string) containertypes.Summary {
	var settings *containertypes.NetworkSettingsSummary
	if ip != "" {
		settings = &containertypes.NetworkSettingsSummary{
			Networks: map[string]*network.EndpointSettings{
				"default": {IPAddress: netip.MustParseAddr(ip)},
			},
		}
	}

	return containertypes.Summary{
		ID:              id,
		Names:           []string{name},
		Labels:          labels,
		State:           state,
		NetworkSettings: settings,
	}
}

func assertDesiredRecordsEqual(t *testing.T, got, want []contracts.DesiredRecord) {
	t.Helper()

	if len(got) != len(want) {
		t.Fatalf("expected %d desired records, got %d (%+v)", len(want), len(got), got)
	}

	for i := range want {
		if !reflect.DeepEqual(got[i], want[i]) {
			t.Fatalf("unexpected desired record at %d: got %+v want %+v", i, got[i], want[i])
		}
	}
}
