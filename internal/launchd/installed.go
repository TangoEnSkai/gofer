package launchd

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"reflect"
	"strconv"
)

// Installed is what gofer reads back from an agent's plist.
type Installed struct {
	// ProgramArguments is the command launchd runs, the executable first.
	ProgramArguments []string
	// Env is the job's environment.
	Env map[string]string
	// LogPath receives the job's stdout.
	LogPath string

	plist any
}

// ReadInstalled reads the named routine's plist. The error wraps
// fs.ErrNotExist when the routine is not installed.
func (m Manager) ReadInstalled(name string) (Installed, error) {
	path, err := m.PlistPath(name)
	if err != nil {
		return Installed{}, err
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return Installed{}, fmt.Errorf("launchd: %w", err)
	}
	in, err := parseInstalled(data)
	if err != nil {
		return Installed{}, fmt.Errorf("launchd: %s: %w", path, err)
	}
	return in, nil
}

// Matches reports whether j would be installed with the same settings. Only
// the content counts, not how the plist is formatted.
func (in Installed) Matches(j Job) (bool, error) {
	data, err := j.Plist()
	if err != nil {
		return false, err
	}
	want, err := parsePlist(data)
	if err != nil {
		return false, err
	}
	return reflect.DeepEqual(in.plist, want), nil
}

func parseInstalled(data []byte) (Installed, error) {
	v, err := parsePlist(data)
	if err != nil {
		return Installed{}, err
	}
	dict, ok := v.(map[string]any)
	if !ok {
		return Installed{}, errors.New("plist is not a dictionary")
	}
	in := Installed{plist: v, Env: map[string]string{}}
	args, _ := dict["ProgramArguments"].([]any)
	for _, a := range args {
		s, ok := a.(string)
		if !ok {
			return Installed{}, errors.New("plist has a program argument that is not a string")
		}
		in.ProgramArguments = append(in.ProgramArguments, s)
	}
	if len(in.ProgramArguments) == 0 {
		return Installed{}, errors.New("plist has no program arguments")
	}
	env, _ := dict["EnvironmentVariables"].(map[string]any)
	for k, v := range env {
		if s, ok := v.(string); ok {
			in.Env[k] = s
		}
	}
	in.LogPath, _ = dict["StandardOutPath"].(string)
	return in, nil
}

// maxPlistDepth bounds nesting; gofer's own plists are three levels deep.
const maxPlistDepth = 16

// parsePlist decodes the XML property list types gofer writes, and booleans,
// into string, int, bool, []any and map[string]any.
func parsePlist(data []byte) (any, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	for {
		tok, err := dec.Token()
		if errors.Is(err, io.EOF) {
			return nil, errors.New("plist is empty")
		}
		if err != nil {
			return nil, err
		}
		if start, ok := tok.(xml.StartElement); ok && start.Name.Local != "plist" {
			return plistValue(dec, start, 0)
		}
	}
}

func plistValue(dec *xml.Decoder, start xml.StartElement, depth int) (any, error) {
	if depth > maxPlistDepth {
		return nil, errors.New("plist is nested too deeply")
	}
	switch start.Name.Local {
	case "string", "integer":
		var s string
		if err := dec.DecodeElement(&s, &start); err != nil {
			return nil, err
		}
		if start.Name.Local == "string" {
			return s, nil
		}
		return strconv.Atoi(s)
	case "true", "false":
		return start.Name.Local == "true", dec.Skip()
	case "array":
		list := []any{}
		for {
			child, err := nextElement(dec)
			if err != nil || child == nil {
				return list, err
			}
			v, err := plistValue(dec, *child, depth+1)
			if err != nil {
				return nil, err
			}
			list = append(list, v)
		}
	case "dict":
		dict := map[string]any{}
		for {
			child, err := nextElement(dec)
			if err != nil || child == nil {
				return dict, err
			}
			if child.Name.Local != "key" {
				return nil, fmt.Errorf("plist has <%s> where a key belongs", child.Name.Local)
			}
			var key string
			if err := dec.DecodeElement(&key, child); err != nil {
				return nil, err
			}
			if child, err = nextElement(dec); err != nil {
				return nil, err
			}
			if child == nil {
				return nil, fmt.Errorf("plist key %q has no value", key)
			}
			if dict[key], err = plistValue(dec, *child, depth+1); err != nil {
				return nil, err
			}
		}
	}
	return nil, fmt.Errorf("plist has an unsupported <%s>", start.Name.Local)
}

// nextElement returns the next child element, or nil at the end of the parent.
func nextElement(dec *xml.Decoder) (*xml.StartElement, error) {
	for {
		tok, err := dec.Token()
		if err != nil {
			return nil, err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			return &t, nil
		case xml.EndElement:
			return nil, nil
		}
	}
}
