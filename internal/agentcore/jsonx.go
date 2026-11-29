package agentcore

import "encoding/json"

func jsonMarshalImpl(v any) ([]byte, error) { return json.Marshal(v) }

func jsonUnmarshalImpl(s string, v any) error { return json.Unmarshal([]byte(s), v) }
