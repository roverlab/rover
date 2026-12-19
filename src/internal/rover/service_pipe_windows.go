//go:build windows

package rover

import (
	"context"
	"net"

	"github.com/Microsoft/go-winio"
)

const servicePipe = `\\.\pipe\roverservice`

func dialService(ctx context.Context) (net.Conn, error) {
	return winio.DialPipeContext(ctx, servicePipe)
}
