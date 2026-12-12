//go:build !minimal

package telegram

import (
	"errors"
	"fmt"
	"net/http"
	"sync"
	"time"
)

// TransportSettings reads only the transport choices of the administrative bot.
type TransportSettings interface {
	GetTelegramTransportMode() (string, error)
	GetTelegramOutboundTag() (string, error)
	GetTelegramProxyURL() (string, error)
	GetTelegramProxyUsername() (string, error)
	GetTelegramProxyPassword() (string, error)
}

// RuntimeProvider supplies an approved client bound to the active Core.
type RuntimeProvider interface {
	CoreHTTPClient(tag string, timeout time.Duration) (*http.Client, error)
}

// ClientFactory constructs clients under the product's proxy admission policy.
// An empty URL requests the normal direct client.
type ClientFactory func(proxyURL, username, password string) (*http.Client, error)

// ClientResolver owns the cache for one product binding. Fixing the factory
// at construction prevents a cached client from crossing admission policies.
type ClientResolver struct {
	factory ClientFactory
	mu      sync.RWMutex
	client  *http.Client
	config  proxyConfig
}

func NewClientResolver(factory ClientFactory) *ClientResolver {
	return &ClientResolver{factory: factory}
}

// Resolve reports whether the returned client belongs to this call.
// A shared or supplied client must not be closed by an individual operation.
func (r *ClientResolver) Resolve(supplied *http.Client, settings TransportSettings, runtime RuntimeProvider) (*http.Client, bool, error) {
	if supplied != nil {
		return supplied, false, nil
	}
	if settings == nil {
		return nil, false, fmt.Errorf("telegram settings are unavailable")
	}

	// Outbound transport: dial through a running sing-box outbound. Built fresh
	// each call (depends on the live core, which changes across restarts), so it
	// is not cached.
	mode, err := settings.GetTelegramTransportMode()
	if err != nil {
		return nil, false, fmt.Errorf("read telegram transport mode: %w", err)
	}
	if mode == "outbound" {
		tag, err := settings.GetTelegramOutboundTag()
		if err != nil {
			return nil, false, fmt.Errorf("read telegram outbound tag: %w", err)
		}
		if runtime == nil {
			return nil, false, fmt.Errorf("telegram runtime is not configured")
		}
		client, err := runtime.CoreHTTPClient(tag, 10*time.Second)
		return client, err == nil && client != nil, err
	}

	cfg, err := telegramProxyConfig(settings)
	if err != nil {
		return nil, false, err
	}
	if r == nil || r.factory == nil {
		return nil, false, errors.New("telegram direct/proxy client factory unavailable")
	}
	r.mu.RLock()
	if r.client != nil && r.config == cfg {
		client := r.client
		r.mu.RUnlock()
		return client, false, nil
	}
	r.mu.RUnlock()
	r.mu.Lock()
	if r.client != nil && r.config == cfg {
		client := r.client
		r.mu.Unlock()
		return client, false, nil
	}

	client, err := r.factory(cfg.url, cfg.username, cfg.password)
	if err != nil {
		r.mu.Unlock()
		return nil, false, err
	}
	if client == nil {
		r.mu.Unlock()
		return nil, false, errors.New("telegram direct/proxy client unavailable")
	}
	if client.Transport == nil {
		if transport, ok := http.DefaultTransport.(*http.Transport); ok {
			client.Transport = transport.Clone()
		}
	}
	previous := r.client
	r.client = client
	r.config = cfg
	r.mu.Unlock()
	closeTelegramIdleConnections(previous)
	return client, false, nil
}

// Reset releases component-owned idle HTTP connections on lifecycle stop.
func (r *ClientResolver) Reset() {
	r.mu.Lock()
	previous := r.client
	r.client = nil
	r.config = proxyConfig{}
	r.mu.Unlock()
	closeTelegramIdleConnections(previous)
}

func closeTelegramIdleConnections(client *http.Client) {
	if client != nil {
		client.CloseIdleConnections()
	}
}
