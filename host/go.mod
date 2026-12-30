module simple-tray-host

go 1.27.0

require (
	github.com/go-ole/go-ole v1.3.0
	github.com/go-webgpu/goffi v0.6.10
	github.com/godbus/dbus/v5 v5.2.4
	github.com/gogpu/systray v0.4.3
	golang.org/x/sys v0.51.0
)

replace github.com/gogpu/systray => github.com/BladeFong/systray v0.4.4-0.20261230030641-9979c0e2fb25
