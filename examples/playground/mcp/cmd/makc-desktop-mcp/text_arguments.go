package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Typed tool validation can echo invalid values and replace lone surrogates
// before the handler runs. Check only set_text here; keep the SDK's schemas.
func guardTextArguments(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		call, ok := req.(*mcp.CallToolRequest)
		if ok && call.Params != nil && call.Params.Name == "makc_set_text" {
			if err := validateTextArguments(call.Params.Arguments); err != nil {
				result := new(mcp.CallToolResult)
				result.SetError(err)
				return result, nil
			}
		}
		return next(ctx, method, req)
	}
}

func validateTextArguments(raw json.RawMessage) error {
	const required = "snapshot_id, ref and text are required strings"
	if len(raw) == 0 {
		return errors.New(required)
	}
	if !json.Valid(raw) || !validJSONUnicode(raw) {
		return errors.New("set_text arguments must contain valid Unicode JSON")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	if start, err := dec.Token(); err != nil || start != json.Delim('{') {
		return errors.New(required)
	}
	seen := make(map[string]bool, 3)
	for dec.More() {
		key, err := dec.Token()
		if err != nil || key != "snapshot_id" && key != "ref" && key != "text" {
			return errors.New("set_text does not accept additional properties")
		}
		name := key.(string)
		if seen[name] {
			return errors.New("duplicate set_text argument")
		}
		seen[name] = true
		value, err := dec.Token()
		if _, ok := value.(string); err != nil || !ok {
			return errors.New(name + " must be a string")
		}
	}
	if len(seen) != 3 {
		return errors.New(required)
	}
	return nil
}

// json.Valid checks the escape syntax but accepts malformed UTF-16. Skip
// escaped backslashes so a literal "\ud800" is distinct from a lone surrogate.
func validJSONUnicode(raw []byte) bool {
	if !utf8.Valid(raw) {
		return false
	}
	high := false
	for i := 0; i < len(raw); i++ {
		if raw[i] != '\\' {
			if high {
				return false
			}
			continue
		}
		i++
		if i >= len(raw) || raw[i] != 'u' {
			if high {
				return false
			}
			continue
		}
		if i+4 >= len(raw) {
			return false
		}
		unit, err := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if err != nil || high != (unit >= 0xdc00 && unit <= 0xdfff) {
			return false
		}
		high = unit >= 0xd800 && unit <= 0xdbff
		i += 4
	}
	return !high
}
