package mcp

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"syscall"
	"time"

	"github.com/futuretea/rancher-mcp-server/pkg/client/norman"
	"github.com/futuretea/rancher-mcp-server/pkg/client/steve"
	"github.com/futuretea/rancher-mcp-server/pkg/core/config"
	"github.com/futuretea/rancher-mcp-server/pkg/toolset"
	"github.com/rancher/norman/clientbase"
)

// Static Rancher tools and health checks share schema discovery. Kubernetes
// tools can use Steve independently, even if Rancher discovery is pending.
type staticRancherResolver struct {
	config config.StaticConfig
	steve  *steve.Client

	mu      sync.Mutex
	attempt *rancherDiscovery
}

type rancherDiscovery struct {
	done   chan struct{}
	client *toolset.CombinedClient // published by closing done
}

func (r *staticRancherResolver) discovery() *rancherDiscovery {
	r.mu.Lock()
	defer r.mu.Unlock()
	if a := r.attempt; a != nil {
		select {
		case <-a.done:
			if a.client.Norman != nil {
				return a
			}
		default:
			return a
		}
	}

	a := &rancherDiscovery{done: make(chan struct{})}
	r.attempt = a
	go func() {
		n, err := norman.NewClient(&r.config)
		a.client = toolset.NewCombinedClient(n, r.steve, false)
		if err != nil {
			a.client.SetNormanError(rancherConnectionError(err))
		}
		close(a.done)
	}()
	return a
}

func (r *staticRancherResolver) Resolve(ctx context.Context) (*toolset.CombinedClient, error) {
	a := r.discovery()
	select {
	case <-a.done:
		return a.client, nil
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func (r *staticRancherResolver) health(ctx context.Context) CapabilityStatus {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	client, err := r.Resolve(ctx)
	if err == nil {
		err = toolset.NormanInitCause(client)
	}
	if err == nil {
		err = client.Norman.CheckConnection(ctx)
		if err != nil {
			err = rancherConnectionError(err)
		}
	}
	status := CapabilityStatus{Configured: true, Available: err == nil}
	if err != nil {
		status.Reason = err.Error()
	}
	return status
}

// The SDK's error can contain the upstream body and URL. Only expose a
// diagnostic category or HTTP status to tool callers and unauthenticated probes.
func rancherConnectionError(err error) error {
	var apiErr *clientbase.APIError
	var dnsErr *net.DNSError
	switch {
	case errors.As(err, &apiErr):
		return fmt.Errorf("received HTTP %d from Rancher", apiErr.StatusCode)
	case errors.As(err, &dnsErr):
		return errors.New("could not resolve the Rancher host")
	case errors.Is(err, context.DeadlineExceeded):
		return errors.New("connection to Rancher timed out")
	case errors.Is(err, syscall.ECONNREFUSED):
		return errors.New("connection refused by Rancher")
	default:
		return errors.New("failed to connect to Rancher or load its API schema")
	}
}
