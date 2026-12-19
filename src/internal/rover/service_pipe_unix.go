//go:build !windows

package rover

import (
	"context"
	"net"
	"time"
)

func dialService(ctx context.Context) (net.Conn, error) {
	return (&net.Dialer{Timeout: 3 * time.Second}).DialContext(ctx, "unix", "/var/run/roverservice.sock")
}
