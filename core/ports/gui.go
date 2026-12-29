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

type DisplayCapturer interface {
	CaptureDisplay(context.Context, SessionInfo, Display) (image.Image, GUIError)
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
	Foreground          bool
	Client              Rect
	Logical, Physical   Rect
	Scale               float64
}

type Element struct {
	ID, Parent, Role, Name string
	Enabled                bool
	Bounds                 Bounds
	Actions                []string `json:",omitempty"`
	Focused                bool     `json:",omitempty"`
	Value                  *string  `json:",omitempty"`
	State                  string   `json:",omitempty"`
	AutomationID           string   `json:",omitempty"`
}

type Action struct {
	Action, Ref, Text, Key string
	Modifiers              []string
	Point                  Point
	Path                   []Point
	Report                 *ActionReport `json:"-"`
	Delta                  int
	Target                 *Element
}

// Verification describes an observed postcondition, independently of dispatch.
type ActionReport struct {
	Delivery, Verification, Method string
	PointerPathObserved            bool
	PointerReason                  string
	ActivationStage                string
	Activated                      *Window
}

// Keep the stable error code (also used by audit) separate from a small,
// non-sensitive observation. Never forward arbitrary peer text as a reason.
type pointerFailure struct {
	error
	reason string
}

func (e pointerFailure) Unwrap() error         { return e.error }
func (e pointerFailure) PointerReason() string { return e.reason }

func WithPointerReason(err error, reason string) error {
	if err == nil || err.Error() != "ERR_POINTER_MISMATCH" && err.Error() != "ERR_OUTCOME_UNKNOWN" {
		return err
	}
	switch reason {
	case "stationary_timeout", "off_target", "button_changed", "button_timeout", "late_sample", "position_changed", "unrepresentable":
		return pointerFailure{err, reason}
	}
	return err
}

type activationFailure struct {
	error
	stage string
}

func (e activationFailure) Unwrap() error           { return e.error }
func (e activationFailure) ActivationStage() string { return e.stage }

// Only send stage names from this fixed vocabulary across a trust boundary.
func WithActivationStage(err error, stage string) error {
	if err != nil {
		switch stage {
		case "target", "restore", "request", "window_pattern", "final_request", "verify":
			return activationFailure{err, stage}
		}
	}
	return err
}
