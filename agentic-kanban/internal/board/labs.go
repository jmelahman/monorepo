package board

import (
	"errors"
	"fmt"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Lab is .board/labs/<name>.json: a parameterised command the user can run from
// the UI to compare rendered stills against the board's baseline.
type Lab struct {
	Name     string     `json:"name"`
	Title    string     `json:"title"`
	Params   []LabParam `json:"params,omitempty"`
	Command  string     `json:"command"`
	Resource string     `json:"resource,omitempty"`
	Shots    []string   `json:"shots,omitempty"`
}

// LabParam declares one typed input to a lab's command template.
type LabParam struct {
	Name    string   `json:"name"`
	Label   string   `json:"label,omitempty"`
	Type    string   `json:"type"`
	Min     *float64 `json:"min,omitempty"`
	Max     *float64 `json:"max,omitempty"`
	Step    *float64 `json:"step,omitempty"`
	Options []string `json:"options,omitempty"`
	Default any      `json:"default,omitempty"`
}

var (
	labNameRE     = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]*$`)
	placeholderRE = regexp.MustCompile(`\{([a-zA-Z0-9_-]+)\}`)
)

func (s *Store) labsDir() string { return filepath.Join(s.dir(), "labs") }

// ListLabs reads every valid .board/labs/<name>.json sorted by name.
// Missing .board/labs returns an empty slice and no error.
func (s *Store) ListLabs() ([]Lab, error) {
	entries, err := os.ReadDir(s.labsDir())
	if errors.Is(err, fs.ErrNotExist) {
		return []Lab{}, nil
	}
	if err != nil {
		return nil, err
	}
	out := []Lab{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !labNameRE.MatchString(name) {
			continue
		}
		lab, err := s.GetLab(name)
		if err != nil {
			continue
		}
		out = append(out, lab)
	}
	slices.SortFunc(out, func(a, b Lab) int { return strings.Compare(a.Name, b.Name) })
	return out, nil
}

// GetLab reads and validates .board/labs/<name>.json.
func (s *Store) GetLab(name string) (Lab, error) {
	if !labNameRE.MatchString(name) {
		return Lab{}, ErrNotFound
	}
	var lab Lab
	if err := readJSON(filepath.Join(s.labsDir(), name+".json"), &lab); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Lab{}, ErrNotFound
		}
		return Lab{}, err
	}
	lab.Name = name
	if strings.TrimSpace(lab.Title) == "" {
		lab.Title = name
	}
	if err := lab.validate(); err != nil {
		return Lab{}, fmt.Errorf("lab %s: %w", name, err)
	}
	return lab, nil
}

func (l *Lab) validate() error {
	if strings.TrimSpace(l.Command) == "" {
		return errors.New("command is empty")
	}
	seen := map[string]bool{}
	for _, p := range l.Params {
		if !labNameRE.MatchString(strings.ToLower(p.Name)) {
			return fmt.Errorf("invalid param name %q", p.Name)
		}
		if seen[p.Name] {
			return fmt.Errorf("duplicate param %q", p.Name)
		}
		seen[p.Name] = true
		switch p.Type {
		case "number":
			if p.Min != nil && p.Max != nil && *p.Min > *p.Max {
				return fmt.Errorf("param %q: min > max", p.Name)
			}
		case "enum":
			if len(p.Options) == 0 {
				return fmt.Errorf("param %q: enum has no options", p.Name)
			}
		case "bool":
		default:
			return fmt.Errorf("param %q: unsupported type %q", p.Name, p.Type)
		}
	}
	return nil
}

// RenderCommand validates values against the lab's declared params and formats
// the command template with safe shell quoting (no injection, single-pass).
func (l *Lab) RenderCommand(values map[string]any) (string, error) {
	byName := make(map[string]LabParam, len(l.Params))
	for _, p := range l.Params {
		byName[p.Name] = p
	}
	for k := range values {
		if _, ok := byName[k]; !ok {
			return "", fmt.Errorf("unknown parameter %q", k)
		}
	}

	formatted := make(map[string]string, len(l.Params))
	for _, p := range l.Params {
		raw, ok := values[p.Name]
		if !ok || raw == nil {
			raw = p.Default
		}
		if raw == nil {
			return "", fmt.Errorf("missing parameter %q", p.Name)
		}
		val, err := formatLabValue(p, raw)
		if err != nil {
			return "", err
		}
		formatted[p.Name] = val
	}

	var firstErr error
	rendered := placeholderRE.ReplaceAllStringFunc(l.Command, func(match string) string {
		if firstErr != nil {
			return match
		}
		name := match[1 : len(match)-1]
		val, ok := formatted[name]
		if !ok {
			firstErr = fmt.Errorf("command references undeclared parameter %q", name)
			return match
		}
		return val
	})
	if firstErr != nil {
		return "", firstErr
	}
	return rendered, nil
}

func formatLabValue(p LabParam, raw any) (string, error) {
	switch p.Type {
	case "number":
		var f float64
		switch v := raw.(type) {
		case float64:
			f = v
		case int:
			f = float64(v)
		case int64:
			f = float64(v)
		default:
			return "", fmt.Errorf("parameter %q must be a number", p.Name)
		}
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return "", fmt.Errorf("parameter %q must be finite", p.Name)
		}
		if p.Min != nil && f < *p.Min {
			return "", fmt.Errorf("parameter %q = %v is below min %v", p.Name, f, *p.Min)
		}
		if p.Max != nil && f > *p.Max {
			return "", fmt.Errorf("parameter %q = %v is above max %v", p.Name, f, *p.Max)
		}
		return strconv.FormatFloat(f, 'f', -1, 64), nil
	case "bool":
		b, ok := raw.(bool)
		if !ok {
			return "", fmt.Errorf("parameter %q must be a boolean", p.Name)
		}
		return strconv.FormatBool(b), nil
	case "enum":
		s, ok := raw.(string)
		if !ok {
			return "", fmt.Errorf("parameter %q must be a string", p.Name)
		}
		if strings.ContainsRune(s, 0) {
			return "", fmt.Errorf("parameter %q contains NUL byte", p.Name)
		}
		if !slices.Contains(p.Options, s) {
			return "", fmt.Errorf("parameter %q = %q is not one of %q", p.Name, s, p.Options)
		}
		return shellQuote(s), nil
	default:
		return "", fmt.Errorf("parameter %q has unsupported type %q", p.Name, p.Type)
	}
}

// shellQuote wraps s in POSIX single quotes, escaping embedded single quotes.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
