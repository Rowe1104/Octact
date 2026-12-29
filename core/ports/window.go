package ports

// WindowState stores logical dimensions only. Active reads current inbound
// connection count on close (including OS shortcuts), independent of UI polling.
type WindowState struct {
	Width       int
	Height      int
	Maximized   bool
	Version     string      `json:"-"`
	CloseToTray func() bool `json:"-"`
	Theme       string      `json:"-"`
	Active      func() int  `json:"-"`
}

func (w WindowState) Valid() bool {
	return w.Width >= 720 && w.Width <= 16384 && w.Height >= 480 && w.Height <= 16384
}
