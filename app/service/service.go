// Package service defines the lifecycle contract shared by Mulan services.
package service

import "context"

// Servicer is a service managed by an application. Implementations must allow
// Shutdown or Close to run concurrently with Serve.
type Servicer interface {
	// Serve runs the service and reports startup or runtime failures.
	Serve() error
	// Shutdown stops accepting work and drains pending work within ctx.
	Shutdown(context.Context) error
	// Close stops immediately, including during a pending Shutdown.
	Close() error
}
