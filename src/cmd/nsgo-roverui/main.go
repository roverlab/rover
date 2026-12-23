// Command nsgo-roverui customizes the TSX build hook for Rover's single entry.
package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/nsgo-dev/nsgo-tsx/pkg/bundler"
	"github.com/nsgo-dev/nsgo/toolplugin"
)

func main() { toolplugin.Handle(hook) }

func upstream(req *toolplugin.Request) (*toolplugin.Response, error) {
	input, err := json.Marshal(req)
	if err != nil {
		return nil, err
	}
	cmd := exec.Command("go", "tool", "nsgo-tsx")
	cmd.Dir, cmd.Stdin, cmd.Stderr = req.Dir, bytes.NewReader(input), os.Stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var resp toolplugin.Response
	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, err
	}
	return &resp, nil
}

func stripMap(code string) string {
	const marker = "\n//# sourceMappingURL=data:application/json;base64,"
	if i := strings.LastIndex(code, marker); i >= 0 && !strings.Contains(strings.TrimSpace(code[i+len(marker):]), "\n") {
		return code[:i+1]
	}
	return code
}

func hook(req *toolplugin.Request) (*toolplugin.Response, error) {
	if req.Hook != toolplugin.Build || req.Dev || (!req.TestBinary && !req.Release) {
		return upstream(req)
	}
	if req.Site {
		resp, err := upstream(req)
		if err != nil || resp.Web == nil {
			return resp, err
		}
		for i, file := range resp.Web.Files {
			body := stripMap(file.Content)
			if body == file.Content {
				continue
			}
			name := toolplugin.HashedName(file.Name, []byte(body))
			resp.Web.Files[i] = toolplugin.File{Name: name, Content: body}
			for j, url := range resp.Web.Realm {
				if url == file.Name {
					resp.Web.Realm[j] = name
				}
			}
			for j := range resp.Files {
				resp.Files[j].Content = strings.ReplaceAll(resp.Files[j].Content, file.Name, name)
			}
		}
		return resp, nil
	}
	const entry = "ui/App.tsx"
	main, chunks, err := bundler.CompileSplit(os.DirFS(req.Dir), entry)
	if err != nil {
		return nil, err
	}
	var source strings.Builder
	source.WriteString(`package main
import ("fmt"; "github.com/nsgo-dev/nsgo-tsx/pkg/tsx")
func init() {
 chunks := map[string]string{
`)
	for _, key := range slices.Sorted(maps.Keys(chunks)) {
		fmt.Fprintf(&source, "%q: %q,\n", key, stripMap(chunks[key]))
	}
	fmt.Fprintf(&source, `}
 tsxRoot = tsx.SplitApp(%q, %q, func(key string) (string,error) {
  code, ok := chunks[key]
  if !ok { return "", fmt.Errorf("unknown UI chunk: %%s", key) }
  return code, nil
 })
}
`, entry, stripMap(main))
	resp := &toolplugin.Response{Files: []toolplugin.File{{Name: "split.go", Content: source.String()}}}
	if !req.TestBinary {
		resp.Tags = []string{"nsgo_bundled"}
	}
	return resp, nil
}
