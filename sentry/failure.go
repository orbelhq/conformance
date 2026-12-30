package sentry

import (
	"bytes"
	"encoding/json"
	"strings"
)

// Failure is one event that says what broke.
type Failure struct {
	Exceptions exceptions `json:"exception"`
	User       struct {
		Address string `json:"ip_address"`
	} `json:"user"`
	Request struct {
		Headers json.RawMessage   `json:"headers"`
		Cookies json.RawMessage   `json:"cookies"`
		Body    json.RawMessage   `json:"data"`
		Server  map[string]string `json:"env"`
	} `json:"request"`
	Library library         `json:"sdk"`
	Server  string          `json:"server_name"`
	Modules json.RawMessage `json:"modules"`
}

// library is the program that wrote the event. It can ask the service to add the address of the caller.
type library struct {
	Settings struct {
		InferAddress string `json:"infer_ip"`
	} `json:"settings"`
}

// exceptions are the failure and its causes.
type exceptions []struct {
	Value string `json:"value"`
}

// UnmarshalJSON reads the two forms that Sentry accepts: a list, or an object that holds this list in `values`.
func (e *exceptions) UnmarshalJSON(text []byte) error {
	type list exceptions

	if bytes.HasPrefix(bytes.TrimSpace(text), []byte("[")) {
		return json.Unmarshal(text, (*list)(e))
	}

	return json.Unmarshal(text, &struct {
		Values *list `json:"values"`
	}{(*list)(e)})
}

// Mentions is true when the failure, or one of its causes, holds this message.
func (f Failure) Mentions(message string) bool {
	for _, one := range f.Exceptions {
		if strings.Contains(one.Value, message) {
			return true
		}
	}

	return false
}

// ForbiddenFields names the fields that hold something about the caller, or that the libraries of Sentry add by
// themselves.
func (f Failure) ForbiddenFields() []string {
	var found []string

	for name, isThere := range map[string]bool{
		"user.ip_address":         f.User.Address != "",
		"request.headers":         holdsSomething(f.Request.Headers),
		"request.cookies":         holdsSomething(f.Request.Cookies),
		"request.data":            holdsSomething(f.Request.Body),
		"request.env.REMOTE_ADDR": f.Request.Server["REMOTE_ADDR"] != "",
		"server_name":             f.Server != "",
		"modules":                 holdsSomething(f.Modules),
		"sdk.settings.infer_ip":   f.Library.Settings.InferAddress == "auto",
	} {
		if isThere {
			found = append(found, name)
		}
	}

	return found
}

func holdsSomething(field json.RawMessage) bool {
	switch string(field) {
	case "", "null", `""`, "{}", "[]":
		return false
	default:
		return true
	}
}
