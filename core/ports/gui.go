package ports

import (
	"context"
	"image"
)

// GUIHost is implemented by platforms with a native desktop adapter.
type GUIHost interface {
	GUI(context.Context) Desktop
}

type Desktop interface {
	Session(context.Context) (SessionInfo, GUIError)
	Windows(context.Context, string) ([]Window, GUIError)
	Controls(context.Context, Window) ([]Element, GUIError)
	Capture(context.Context, Window) (image.Image, GUIError)
	Act(context.Context, Window, Action) error
}

type GUIError string

func (e GUIError) Error() string { return string(e) }

type SessionInfo struct {
	Generation, Primary string
	Displays            []Display
}

type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type Bounds struct {
	Start Point `json:"start"`
	End   Point `json:"end"`
}

type Rect struct {
	X      int `json:"x"`
	Y      int `json:"y"`
	Width  int `json:"width"`
	Height int `json:"height"`
}

type Display struct {
	ID       string  `json:"id"`
	Logical  Rect    `json:"logical"`
	Physical Rect    `json:"physical"`
	Scale    float64 `json:"scale_factor"`
}

type Window struct {
	Session, ID         string
	PID                 int
	Title               string
	Elevated, Minimized bool
	Logical, Physical   Rect
	Scale               float64
}

type Element struct {
	ID, Parent, Role, Name string
	Enabled                bool
	Bounds                 Bounds
}

type Action struct {
	Action, Ref, Text, Key string
	Modifiers              []string
	Point, From, To        Point
	Delta                  int
	Target                 *Element
}
