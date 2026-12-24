// Package ports defines the platform services consumed by the application.
package ports

// Platform identifies the compiled target. It grants no runtime permissions.
type Platform interface {
	Target() (os, arch string)
}
