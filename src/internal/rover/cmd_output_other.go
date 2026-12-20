//go:build !windows

package rover

func decodeWindowsOutput(out []byte) string {
	return string(out)
}
