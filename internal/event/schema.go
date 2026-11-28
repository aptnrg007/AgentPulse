package event

import _ "embed"

// Schema is the JSON Schema of the envelope.
//
//go:embed schema.json
var Schema []byte
