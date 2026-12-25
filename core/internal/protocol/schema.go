package protocol

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"github.com/santhosh-tekuri/jsonschema/v6"
	"octact/docs/architecture"
)

// Code is safe to report without including any untrusted payload.
type Code string

func (c Code) Error() string { return string(c) }

const (
	ErrParse    Code = "ERR_PARSE"
	ErrRequest  Code = "ERR_INVALID_REQUEST"
	ErrMethod   Code = "ERR_METHOD_NOT_FOUND"
	ErrParams   Code = "ERR_INVALID_PARAMS"
	ErrVersion  Code = "ERR_VERSION"
	ErrEncoding Code = "ERR_ENCODING"
	ErrLimit    Code = "ERR_LIMIT"
	ErrStream   Code = "ERR_STREAM"
	ErrInternal Code = "ERR_INTERNAL"
)

type contract struct {
	defs    map[string]*jsonschema.Schema
	methods map[string]string
	codes   map[Code]int
}

// Compile only trusted, embedded definitions. Never use a wire value as a URL.
var loadContract = sync.OnceValues(func() (*contract, error) {
	const url = "urn:octact:v1"
	doc, err := jsonschema.UnmarshalJSON(strings.NewReader(architecture.V1()))
	if err != nil {
		return nil, err
	}
	compiler := jsonschema.NewCompiler()
	compiler.UseLoader(jsonschema.SchemeURLLoader{})
	if err := compiler.AddResource(url, doc); err != nil {
		return nil, err
	}
	c := &contract{map[string]*jsonschema.Schema{}, map[string]string{}, map[Code]int{}}
	for key := range doc.(Object)["$defs"].(Object) {
		def, err := compiler.Compile(url + "#/$defs/" + key)
		if err != nil {
			return nil, fmt.Errorf("compile %s: %w", key, err)
		}
		c.defs[key] = def
		if base, ok := strings.CutSuffix(key, "Request"); ok {
			method := (*def.Properties["method"].Const).(string)
			c.methods[method] = base
		}
	}
	for _, variant := range c.defs["error"].OneOf {
		number, err := (*variant.Properties["code"].Const).(json.Number).Int64()
		if err != nil {
			return nil, err
		}
		name := (*variant.Properties["data"].Properties["error_code"].Const).(string)
		c.codes[Code(name)] = int(number)
	}
	return c, nil
})

// Number reports the JSON-RPC code associated with a v1 error.
func (code Code) Number() (int, bool) {
	c, err := loadContract()
	if err != nil {
		return 0, false
	}
	n, ok := c.codes[code]
	return n, ok
}

// ExitStatus maps v1 error names to the CLI categories in interfaces.md.
func (code Code) ExitStatus() (int, bool) {
	n, ok := code.Number()
	if !ok {
		return 0, false
	}
	switch n {
	case -32700, -32600, -32601, -32602, -32015:
		return 2, true
	case -32001, -32034:
		return 10, true
	case -32010, -32011, -32012, -32013, -32014, -32026, -32027, -32028, -32029, -32031:
		return 30, true
	case -32002, -32025:
		return 40, true
	case -32603, -32008, -32020, -32021, -32022, -32023, -32024, -32030:
		return 50, true
	case -32003, -32004, -32005, -32006, -32007, -32009, -32016, -32017, -32018, -32019, -32032, -32033, -32035:
		return 20, true
	default:
		return 0, false
	}
}

// KnownMethod reports membership in the offline v1 contract, not runtime support.
func KnownMethod(name string) bool {
	c, err := loadContract()
	if err != nil {
		return false
	}
	_, ok := c.methods[name]
	return ok
}
