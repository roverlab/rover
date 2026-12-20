//go:build windows

package rover

import (
	"strings"
	"unicode/utf8"

	"golang.org/x/sys/windows"
)

const (
	cpOEM = 1 // CP_OEMCP, the console code page localized tools write with
	cpACP = 0 // CP_ACP fallback
)

// decodeWindowsOutput converts captured output from Windows console tools
// (schtasks, sc, taskkill, ...) to UTF-8. These tools write localized text in
// the console/OEM code page (GBK on Simplified Chinese Windows). Output that
// is already valid UTF-8 (ASCII, PowerShell with explicit UTF-8 output) is
// returned unchanged.
func decodeWindowsOutput(out []byte) string {
	if len(out) == 0 {
		return ""
	}
	if utf8.Valid(out) {
		return string(out)
	}
	for _, codePage := range []uint32{cpOEM, cpACP} {
		if decoded, ok := decodeCodePage(out, codePage); ok {
			return decoded
		}
	}
	return strings.ToValidUTF8(string(out), "\uFFFD")
}

func decodeCodePage(data []byte, codePage uint32) (string, bool) {
	size, err := windows.MultiByteToWideChar(codePage, 0, &data[0], int32(len(data)), nil, 0)
	if err != nil || size <= 0 {
		return "", false
	}
	buf := make([]uint16, size)
	written, err := windows.MultiByteToWideChar(codePage, 0, &data[0], int32(len(data)), &buf[0], size)
	if err != nil || written <= 0 {
		return "", false
	}
	return windows.UTF16ToString(buf[:written]), true
}
