//go:build !minimal

package telegram_test

import (
	"errors"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	telegramservice "github.com/AviaryDevs/solovey-component-telegram/service"
)

func TestTelegramHTTPClientConcurrentReloadRaceAnchor(t *testing.T) {
	var calls atomic.Int32
	resolver := telegramservice.NewClientResolver(func(string, string, string) (*http.Client, error) {
		calls.Add(1)
		return &http.Client{}, nil
	})
	t.Cleanup(resolver.Reset)
	seed, _, err := resolver.Resolve(nil, transportSettings{proxy: "http://192.0.2.42:8080"}, nil)
	if err != nil {
		t.Fatal(err)
	}

	const workers = 64

	clients := make([]*http.Client, workers)
	errs := make(chan error, workers)
	start := make(chan struct{})

	var wg sync.WaitGroup
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			<-start
			client, _, err := resolver.Resolve(nil, transportSettings{}, nil)
			if err != nil {
				errs <- err
				return
			}
			clients[index] = client
		}(i)
	}
	close(start)
	wg.Wait()
	close(errs)

	for err := range errs {
		t.Fatal(err)
	}
	if clients[0] == nil {
		t.Fatal("first worker received nil telegram http client")
	}
	if clients[0] == seed {
		t.Fatal("telegram http client should be replaced when config changes")
	}
	for i, client := range clients {
		if client != clients[0] {
			t.Fatalf("worker %d received a different telegram http client", i)
		}
	}
	if calls.Load() != 2 {
		t.Fatalf("expected one construction per accepted config, got %d", calls.Load())
	}
}

func TestTelegramHTTPClientReusesClientOnSameConfig(t *testing.T) {
	resolver := telegramservice.NewClientResolver(fixtureHTTPClient)
	t.Cleanup(resolver.Reset)
	first, owned, err := resolver.Resolve(nil, transportSettings{}, nil)
	if err != nil || first == nil || owned {
		t.Fatalf("expected a shared client, owned=%t err=%v", owned, err)
	}
	second, _, err := resolver.Resolve(nil, transportSettings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if second != first {
		t.Fatal("expected same config to reuse the telegram http client")
	}
}

func TestTelegramHTTPClientReplacesClientOnDifferentConfig(t *testing.T) {
	var closes atomic.Int32
	resolver := telegramservice.NewClientResolver(func(string, string, string) (*http.Client, error) {
		return &http.Client{Transport: countedIdleTransport{closed: &closes}}, nil
	})
	t.Cleanup(resolver.Reset)
	seed, _, err := resolver.Resolve(nil, transportSettings{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	settings := transportSettings{proxy: "http://192.0.2.42:8080"}
	client, _, err := resolver.Resolve(nil, settings, nil)
	if err != nil {
		t.Fatal(err)
	}
	if client == nil {
		t.Fatal("telegram http client should not be nil")
	}
	if client == seed {
		t.Fatal("expected different config to replace the telegram http client")
	}
	if closes.Load() != 1 {
		t.Fatalf("replacement did not release the old idle connections: %d", closes.Load())
	}
	resolver.Reset()
	if closes.Load() != 2 {
		t.Fatalf("reset did not release the current client: %d", closes.Load())
	}
	newClient, _, err := resolver.Resolve(nil, settings, nil)
	if err != nil || newClient == nil || newClient == client {
		t.Fatalf("reset retained the prior transport: %v", err)
	}
}

func TestTelegramHTTPClientFactoryCannotBypassAdmission(t *testing.T) {
	settings := transportSettings{proxy: "http://192.0.2.42:8080", username: "proxy-user", password: "proxy-pass"}
	if client, owned, err := telegramservice.NewClientResolver(nil).Resolve(nil, settings, nil); client != nil || owned || err == nil {
		t.Fatalf("missing factory accepted: owned=%t err=%v", owned, err)
	}
	accepted := telegramservice.NewClientResolver(fixtureHTTPClient)
	t.Cleanup(accepted.Reset)
	if client, _, err := accepted.Resolve(nil, settings, nil); client == nil || err != nil {
		t.Fatalf("approved fixture rejected: %v", err)
	}
	denied := errors.New("proxy rejected by bound policy")
	rejected := telegramservice.NewClientResolver(func(url, username, password string) (*http.Client, error) {
		if url != settings.proxy || username != settings.username || password != settings.password {
			t.Fatal("proxy choices did not reach the bound factory")
		}
		return nil, denied
	})
	if client, owned, err := rejected.Resolve(nil, settings, nil); client != nil || owned || !errors.Is(err, denied) {
		t.Fatalf("different binding reused an admitted client: owned=%t err=%v", owned, err)
	}
}

func TestTelegramOutboundClientIsRequestOwned(t *testing.T) {
	resolver := telegramservice.NewClientResolver(func(string, string, string) (*http.Client, error) {
		t.Fatal("Core outbound or supplied client invoked the direct/proxy factory")
		return nil, nil
	})
	settings := transportSettings{mode: "outbound", tag: "fixture-outbound"}
	if client, owned, err := resolver.Resolve(nil, settings, nil); client != nil || owned || err == nil {
		t.Fatalf("missing Core accepted: owned=%t err=%v", owned, err)
	}
	calls := 0
	runtime := runtimeClient(func(tag string, timeout time.Duration) (*http.Client, error) {
		if tag != "fixture-outbound" || timeout != 10*time.Second {
			t.Fatalf("wrong Core request: %s %s", tag, timeout)
		}
		calls++
		return &http.Client{}, nil
	})
	first, owned, err := resolver.Resolve(nil, settings, runtime)
	if err != nil || !owned || first == nil {
		t.Fatalf("expected a Core-owned request client: owned=%t err=%v", owned, err)
	}
	second, owned, err := resolver.Resolve(nil, settings, runtime)
	if err != nil || !owned || second == nil || second == first || calls != 2 {
		t.Fatalf("expected a fresh Core client: owned=%t calls=%d err=%v", owned, calls, err)
	}
	if client, owned, err := resolver.Resolve(first, nil, nil); err != nil || owned || client != first {
		t.Fatalf("supplied transport was not passed through: owned=%t err=%v", owned, err)
	}
}

func fixtureHTTPClient(string, string, string) (*http.Client, error) { return &http.Client{}, nil }

type countedIdleTransport struct{ closed *atomic.Int32 }

func (t countedIdleTransport) CloseIdleConnections() { t.closed.Add(1) }
func (countedIdleTransport) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, errors.New("unexpected outbound request")
}

type transportSettings struct{ mode, tag, proxy, username, password string }

func (s transportSettings) GetTelegramTransportMode() (string, error) { return s.mode, nil }
func (s transportSettings) GetTelegramOutboundTag() (string, error)   { return s.tag, nil }
func (s transportSettings) GetTelegramProxyURL() (string, error)      { return s.proxy, nil }
func (s transportSettings) GetTelegramProxyUsername() (string, error) { return s.username, nil }
func (s transportSettings) GetTelegramProxyPassword() (string, error) { return s.password, nil }

type runtimeClient func(string, time.Duration) (*http.Client, error)

func (f runtimeClient) CoreHTTPClient(tag string, timeout time.Duration) (*http.Client, error) {
	return f(tag, timeout)
}
