package schema

import (
	"bytes"
	"encoding/json/v2"
	"fmt"
	"strconv"
)

// ID is a JSON-RPC request identifier.
// The LSP spec allows a string or an integer.
type ID struct {
	str   string
	num   Integer
	isNum bool
}

func NewStringID(s string) ID {
	return ID{str: s}
}

func NewIntegerID(n Integer) ID {
	return ID{num: n, isNum: true}
}

func (id ID) String() string {
	if id.isNum {
		return strconv.Itoa(int(id.num))
	}
	return id.str
}

func (id ID) MarshalJSON() ([]byte, error) {
	if id.isNum {
		return []byte(strconv.Itoa(int(id.num))), nil
	}
	return json.Marshal(id.str)
}

func (id *ID) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return fmt.Errorf("empty request id")
	}

	if data[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		*id = NewStringID(s)
		return nil
	}

	var n Integer
	if err := json.Unmarshal(data, &n); err != nil {
		return fmt.Errorf("request id must be a string or integer")
	}
	*id = NewIntegerID(n)
	return nil
}
