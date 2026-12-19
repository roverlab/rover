// Command nsgo-tsx-rover is the native NSGo + TSX migration of Rover.
// Go owns the database and rule logic; ui/App.tsx draws the native views.
// It is a standalone window: it does not replace the Tauri app and it only
// reads and writes its own database. A missing file starts empty.
//
// The root package stays a thin shell because NSGo builds the main package
// here and nsgo-tsx finds compiler.App entries in root *.go files; the
// backend lives in internal/rover.
package main

import (
	"embed"

	"github.com/nsgo-dev/nsgo-tsx/pkg/compiler"
	"github.com/nsgo-dev/nsgo/core"

	"roverlab.dev/rover/nsgo-tsx-rover/internal/rover"
)

//go:embed ui nsgo.yaml assets/rover-icon.png assets/fonts/TwemojiCountryFlags.woff2
var app embed.FS

//go:embed assets/icon_tray.png
var trayIconPNG []byte

var tsxRoot = compiler.App(app, "ui/App.tsx")

// Match the default content size in src-tauri/tauri.conf.json.
const (
	defaultWindowWidth  = 1000
	defaultWindowHeight = 700
)

// Root keeps the session available from the tray when the main window closes.
func Root(cx *core.Scope) core.Node {
	return rover.Root(cx, tsxRoot, trayIconPNG)
}

func main() {
	rover.Main(Root, defaultWindowWidth, defaultWindowHeight)
}
