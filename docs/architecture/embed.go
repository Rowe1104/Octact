// Package architecture exposes frozen schemas used by the documentation.
package architecture

import _ "embed"

//go:embed v1.schema.json
var schema string

func V1() string { return schema }
