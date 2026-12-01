module github.com/philipsahli/fullharness

go 1.27.2

toolchain go1.27.4

require (
	github.com/BurntSushi/toml v1.6.0
	github.com/coder/acp-go-sdk v0.20.0
	github.com/coder/websocket v1.8.15
	github.com/wailsapp/wails/v3 v3.1.0
)

require (
	github.com/ebitengine/purego v0.11.1 // indirect
	github.com/go-ole/go-ole v1.3.0 // indirect
	github.com/godbus/dbus/v5 v5.2.2 // indirect
	golang.org/x/sys v0.48.0 // indirect
	golang.org/x/term v0.46.0 // indirect
)

// web/node_modules holds a Go package (npm "flatted"); keep it out of ./...
ignore ./web/node_modules
