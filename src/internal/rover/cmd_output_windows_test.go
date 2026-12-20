//go:build windows

package rover

import "testing"

func TestDecodeWindowsOutputDecodesGBK(t *testing.T) {
	// GBK bytes for "指定的服务不存在" and "找不到", typical sc/taskkill output
	// on Simplified Chinese Windows.
	gbk := []byte{0xd6, 0xb8, 0xb6, 0xa8, 0xb5, 0xc4, 0xb7, 0xfe, 0xce, 0xf1, 0xb2, 0xbb, 0xb4, 0xe6, 0xd4, 0xda}
	if got := decodeWindowsOutput(gbk); got != "指定的服务不存在" {
		t.Fatalf("decodeWindowsOutput(GBK sc) = %q", got)
	}
	notFound := []byte{0xd5, 0xd2, 0xb2, 0xbb, 0xb5, 0xbd}
	if got := decodeWindowsOutput(notFound); got != "找不到" {
		t.Fatalf("decodeWindowsOutput(GBK taskkill) = %q", got)
	}
	utf8Text := "错误：中文提示"
	if got := decodeWindowsOutput([]byte(utf8Text)); got != utf8Text {
		t.Fatalf("decodeWindowsOutput(UTF-8) = %q", got)
	}
	if got := decodeWindowsOutput([]byte("ERROR: The specified service does not exist")); got != "ERROR: The specified service does not exist" {
		t.Fatalf("decodeWindowsOutput(ASCII) = %q", got)
	}
	if got := decodeWindowsOutput(nil); got != "" {
		t.Fatalf("decodeWindowsOutput(empty) = %q", got)
	}
}
