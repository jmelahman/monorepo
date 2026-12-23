package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/jmelahman/kanban/internal/client"
	"github.com/spf13/cobra"
)

// insightsKPIs is the part of the kpis section the text report prints.
type insightsKPIs struct {
	Headline string `json:"headline"`
	Note     string `json:"note"`
	Cards    []struct {
		Title     string   `json:"title"`
		Kind      string   `json:"kind"`
		Unit      string   `json:"unit"`
		Value     *float64 `json:"value"`
		Previous  *float64 `json:"previous"`
		Target    *float64 `json:"target"`
		TargetMet *bool    `json:"target_met"`
		Verdict   string   `json:"verdict"`
		Reason    string   `json:"reason"`
	} `json:"cards"`
}

func formatKPIs(w io.Writer, k insightsKPIs) {
	if k.Headline == "" {
		return // an older server
	}
	fmt.Fprintf(w, "Summary\t%s\n", k.Headline)
	if k.Note != "" {
		fmt.Fprintf(w, "\t%s\n", k.Note)
	}
	for _, c := range k.Cards {
		line := formatKPIValue(c.Kind, c.Value) + " " + c.Unit
		if c.Previous != nil && c.Kind != "minutes" {
			line += ", was " + formatKPIValue(c.Kind, c.Previous)
		}
		if c.Target != nil {
			// A sum of minutes is no measure of a target in minutes per hour.
			kind := c.Kind
			if kind == "minutes" {
				kind = "minutes_per_hour"
			}
			line += ", target " + formatKPIValue(kind, c.Target)
			if c.TargetMet != nil {
				line += map[bool]string{true: " (met)", false: " (not met)"}[*c.TargetMet]
			}
		}
		verdict := strings.ReplaceAll(c.Verdict, "_", " ")
		if verdict == "too early" {
			verdict = "too early to tell"
		}
		fmt.Fprintf(w, "  %s\t%s: %s. %s\n", c.Title, line, verdict, c.Reason)
	}
}

func formatKPIValue(kind string, v *float64) string {
	if v == nil {
		return "-"
	}
	switch kind {
	case "usd":
		return fmt.Sprintf("$%.2f", *v)
	case "seconds":
		return time.Duration(*v * float64(time.Second)).Round(time.Minute).String()
	case "rate":
		return strconv.FormatFloat(float64(int(*v*1000+0.5))/10, 'f', -1, 64) + "%"
	}
	return strconv.FormatFloat(float64(int(*v*10+0.5))/10, 'f', -1, 64) + "m"
}

// kpiTargetFlags are the KPIs a target can be set for, in the report's order.
var kpiTargetFlags = []struct{ id, flag, kind, name, usage string }{
	{"cost", "cost", "usd", "Cost per done ticket, at most", "Dollars per done ticket, such as 2.40"},
	{"speed", "speed", "seconds", "Doing to Done, at most", "Typical time from Doing to Done, such as 35m or 1h30m"},
	{"first_pass", "first-pass", "rate", "Passed review first time, at least", "Tickets that pass review the first time, such as 70%"},
	{"follow_up", "follow-up", "rate", "Needed a later fix, at most", "Tickets that need a later fix, such as 10%"},
	{"friction", "friction", "minutes_per_hour", "Lost per hour worked, at most", "Minutes lost per hour worked, such as 5"},
}

func insightsTargetsCmd() *cobra.Command {
	var server string
	var asJSON bool
	root := &cobra.Command{
		Use:   "targets",
		Short: "Show or set the targets of the five Insights KPIs",
		Example: `  kanban insights targets
  kanban insights targets set --speed 35m --first-pass 70%
  kanban insights targets set --cost none`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			targets, err := client.New(resolveURL(cmd, server), nil).KPITargets(cmd.Context())
			if err != nil {
				return err
			}
			return printKPITargets(cmd.OutOrStdout(), targets, asJSON)
		},
	}
	addServerFlag(root, &server)
	root.PersistentFlags().BoolVar(&asJSON, "json", false, "Print JSON")
	set := &cobra.Command{
		Use:   "set",
		Short: "Set or remove targets",
		Long: `Set targets for the Insights KPIs. "none" removes one, and those you don't name
stay as they are.

Only the user can change these: a director or worker is refused.`,
		Args: cobra.NoArgs,
	}
	values := make([]string, len(kpiTargetFlags))
	for i, f := range kpiTargetFlags {
		set.Flags().StringVar(&values[i], f.flag, "", f.usage+", or none")
	}
	set.RunE = func(cmd *cobra.Command, _ []string) error {
		changes := map[string]*float64{}
		for i, f := range kpiTargetFlags {
			if !cmd.Flags().Changed(f.flag) {
				continue
			}
			if strings.TrimSpace(values[i]) == "none" {
				changes[f.id] = nil
				continue
			}
			v, err := parseKPITarget(f.kind, strings.TrimSpace(values[i]))
			if err != nil {
				return fmt.Errorf("invalid --%s %q: %w", f.flag, values[i], err)
			}
			changes[f.id] = &v
		}
		if len(changes) == 0 {
			return errors.New("nothing to set: give a target, such as --speed 35m")
		}
		targets, err := client.New(resolveURL(cmd, server), nil).SetKPITargets(cmd.Context(), changes)
		if err != nil {
			return err
		}
		return printKPITargets(cmd.OutOrStdout(), targets, asJSON)
	}
	root.AddCommand(set)
	return root
}

// parseKPITarget reads a target in the units people use.
func parseKPITarget(kind, s string) (float64, error) {
	switch kind {
	case "seconds":
		d, err := time.ParseDuration(s)
		return d.Seconds(), err
	case "rate":
		digits, ok := strings.CutSuffix(s, "%")
		if !ok {
			return 0, errors.New("want a percentage such as 70%")
		}
		v, err := strconv.ParseFloat(digits, 64)
		return v / 100, err
	default:
		return strconv.ParseFloat(strings.TrimPrefix(s, "$"), 64)
	}
}

func printKPITargets(w io.Writer, targets map[string]*float64, asJSON bool) error {
	if asJSON {
		return json.NewEncoder(w).Encode(map[string]any{"targets": targets})
	}
	for _, f := range kpiTargetFlags {
		text := "no target"
		if v := targets[f.id]; v != nil {
			text = formatKPIValue(f.kind, v)
		}
		fmt.Fprintf(w, "%s: %s\n", f.name, text)
	}
	return nil
}
