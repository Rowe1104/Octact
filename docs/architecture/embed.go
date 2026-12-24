// Package architecture exposes the same frozen schema used by the documentation.
package architecture

import _ "embed"

//go:embed v1.schema.json
var schema string

func V1() string { return schema }

//go:embed policy.schema.json
var policySchema string

func PolicyV1() string { return policySchema }
