package runtime

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/auron-labs/dnsync/internal/config"
	"github.com/auron-labs/dnsync/internal/contracts"
)

// Two dnsync installations share one DNS server that reports no provenance,
// and a container moves from the first host to the second.
func TestAppRunHandsNameOverWhenContainerMovesHost(t *testing.T) {
	t.Parallel()

	synctest.Test(t, func(t *testing.T) {
		provider := contracts.ProviderRef{Type: "adguard", Name: "primary"}
		output := &startupOutputStub{
			provider: provider,
			visible:  []contracts.VisibleRecord{{Output: provider, Hostname: "manual.local", Answer: "10.0.0.50"}},
		}
		startHost := func(source contracts.Source) *bytes.Buffer {
			logs := &bytes.Buffer{}
			app := New(testRuntimeConfig(filepath.Join(t.TempDir(), "state.json")))
			app.registry = testRegistry(stubSourceFactory{source: source}, stubOutputFactory{output: output})
			app.newDeps = func(config.Config) (Deps, error) {
				deps := testRuntimeDeps(RetryPolicy{InitialInterval: time.Second, MaxInterval: time.Second, MaxElapsedTime: time.Second}, shortWatchHintDebounce)
				deps.Logger = slog.New(slog.NewTextHandler(logs, nil))
				deps.RemovalGrace = 10 * time.Minute
				return deps, nil
			}
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- app.Run(ctx) }()
			t.Cleanup(func() {
				cancel()
				if err := <-done; err != nil {
					t.Errorf("run returned error: %v", err)
				}
			})
			synctest.Wait()
			return logs
		}
		answers := func() []string {
			records := output.visibleSnapshot()
			got := make([]string, 0, len(records))
			for _, record := range records {
				got = append(got, record.Hostname+" "+record.Answer)
			}
			slices.Sort(got)
			return got
		}

		session := newWatchSession()
		oldHost := &watchSourceStub{
			startupSourceStub: startupSourceStub{provider: failureTestSource.Provider, desired: desiredFor("app.local")},
			sessions:          []*watchSession{session},
		}
		startHost(oldHost)

		oldHost.mu.Lock()
		oldHost.desired = nil
		oldHost.mu.Unlock()
		session.hints <- struct{}{}

		newRecord := contracts.DesiredRecord{Hostname: "app.local", Answer: "10.0.0.20", Source: contracts.SourceObjectRef{Provider: failureTestSource.Provider, ID: "ctr-2", DisplayName: "svc"}}
		newHostLogs := startHost(&watchSourceStub{
			startupSourceStub: startupSourceStub{provider: failureTestSource.Provider, desired: []contracts.DesiredRecord{newRecord}},
			sessions:          []*watchSession{newWatchSession()},
		})

		time.Sleep(59 * time.Minute)
		synctest.Wait()
		if got, want := answers(), []string{"app.local 10.0.0.10", "manual.local 10.0.0.50"}; !slices.Equal(got, want) {
			t.Fatalf("records before the hour is up = %v, want %v", got, want)
		}

		time.Sleep(7 * time.Minute)
		synctest.Wait()
		if got, want := answers(), []string{"app.local 10.0.0.20", "manual.local 10.0.0.50"}; !slices.Equal(got, want) {
			t.Fatalf("records after the hour = %v, want %v", got, want)
		}
		if got := strings.Count(newHostLogs.String(), "skipping name held by a record"); got != 1 {
			t.Fatalf("held name was logged %d times, want once:\n%s", got, newHostLogs)
		}
	})
}
