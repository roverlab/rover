package rover

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestWritePowerShellScriptUsesUTF8BOM(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "测试.ps1")
	script := "Copy-Item -Path 'D:\\配置\\roverservice.exe' -Destination 'C:\\目标\\roverservice.exe'"
	if err := writePowerShellScript(path, script); err != nil {
		t.Fatal(err)
	}
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(body) < 3 || string(body[:3]) != "\xef\xbb\xbf" {
		t.Fatalf("script does not start with UTF-8 BOM: %q", body[:min(3, len(body))])
	}
	if !strings.Contains(string(body[3:]), script) {
		t.Fatalf("script body missing original content: %q", body)
	}
}

func TestDecodeDialogPathKeepsChineseCharacters(t *testing.T) {
	path := `C:\Users\张三\Desktop\我的配置.yaml`
	encoded := base64.StdEncoding.EncodeToString([]byte(path))
	if got := decodeDialogPath([]byte(encoded + "\r\n")); got != path {
		t.Fatalf("decodeDialogPath(base64) = %q, want %q", got, path)
	}
	if got := decodeDialogPath(nil); got != "" {
		t.Fatalf("decodeDialogPath(empty) = %q, want empty", got)
	}
	if got := decodeDialogPath([]byte("plain-path")); got != "plain-path" {
		t.Fatalf("decodeDialogPath(plain) = %q", got)
	}
}
