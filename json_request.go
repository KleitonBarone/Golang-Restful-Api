package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// nullRejectingRequest marks request types that reject explicit JSON nulls,
// both for the whole body and for every top-level field. Unknown fields fail
// decoding regardless, so no field list is needed.
type nullRejectingRequest interface {
	rejectsNulls()
}

// readJSONRequest reads the complete body and decodes exactly one JSON value
// into T. It rejects text, duplicate fields, unknown fields, and nulls rejected
// by T that encoding/json would otherwise accept. Read errors are returned
// unwrapped. Any error returns the zero value of T.
func readJSONRequest[T any](body io.Reader) (T, error) {
	var request T
	data, err := io.ReadAll(body)
	if err != nil {
		return request, err
	}
	if !validJSONText(data) {
		return request, errors.New("invalid JSON text")
	}
	_, rejectNulls := any(request).(nullRejectingRequest)
	if err := scanTopLevelFields(data, rejectNulls); err != nil {
		return request, err
	}

	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		var zero T
		return zero, err
	}
	return request, nil
}

// validJSONText checks the entire body for a single JSON value and rejects
// text that encoding/json would silently replace. Valid syntax makes escape
// scanning safe, including escaped backslashes.
func validJSONText(body []byte) bool {
	if !utf8.Valid(body) || !json.Valid(body) {
		return false
	}
	for i := 0; i < len(body); i++ {
		if body[i] != '\\' {
			continue
		}
		i++
		if body[i] != 'u' {
			continue
		}
		code, _ := strconv.ParseUint(string(body[i+1:i+5]), 16, 16)
		i += 4
		switch {
		case code >= 0xd800 && code <= 0xdbff:
			if i+6 >= len(body) || body[i+1] != '\\' || body[i+2] != 'u' {
				return false
			}
			low, _ := strconv.ParseUint(string(body[i+3:i+7]), 16, 16)
			if low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 6
		case code >= 0xdc00 && code <= 0xdfff:
			return false
		}
	}
	return true
}

// scanTopLevelFields checks the top-level album fields in one pass before JSON
// decoding can discard repeated names or treat nulls as omitted. Field matching
// follows encoding/json's case folding. rejectNulls rejects a null body and
// every null field value.
func scanTopLevelFields(body []byte, rejectNulls bool) error {
	decoder := json.NewDecoder(bytes.NewReader(body))
	start, err := decoder.Token()
	if err != nil {
		return err
	}
	if start == nil && rejectNulls {
		return errors.New("request body cannot be null")
	}
	if start != json.Delim('{') {
		return nil // The typed decoder reports other invalid request shapes.
	}

	seen := make(map[string]struct{})
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return err
		}
		name := foldJSONFieldName(token.(string))
		if _, exists := seen[name]; exists {
			return errors.New("duplicate field")
		}
		seen[name] = struct{}{}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return err
		}
		if rejectNulls && string(value) == "null" {
			return errors.New("field cannot be null")
		}
	}
	_, err = decoder.Token()
	return err
}

// foldJSONFieldName uses the smallest rune in each Unicode simple-fold set,
// matching encoding/json's case-insensitive field comparison.
func foldJSONFieldName(name string) string {
	return strings.Map(func(r rune) rune {
		for {
			next := unicode.SimpleFold(r)
			if next <= r {
				return next
			}
			r = next
		}
	}, name)
}
