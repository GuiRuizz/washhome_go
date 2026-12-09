package dto

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// FlexibleTime accepts the ISO-8601 variants produced by Dart/Flutter as well
// as the standard RFC3339 format. When no timezone is provided, the local
// timezone of the server is used.
type FlexibleTime struct {
	time.Time
}

var acceptedTimeLayouts = []string{
	time.RFC3339Nano,
	time.RFC3339,
	"2006-01-02T15:04:05.999999999",
	"2006-01-02T15:04:05.999",
	"2006-01-02T15:04:05",
	"2006-01-02 15:04:05",
	"2006-01-02T15:04",
	"2006-01-02",
}

func (t *FlexibleTime) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	if raw == "null" || raw == `""` {
		t.Time = time.Time{}
		return nil
	}
	raw = strings.Trim(raw, `"`)

	for _, layout := range acceptedTimeLayouts {
		if parsed, err := time.ParseInLocation(layout, raw, time.Local); err == nil {
			t.Time = parsed
			return nil
		}
	}
	return fmt.Errorf("data/hora inválida: %q", raw)
}

func (t FlexibleTime) MarshalJSON() ([]byte, error) {
	return json.Marshal(t.Time)
}
