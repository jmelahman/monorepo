// Command decision replays synthetic or redacted decision inputs against local kev.
package main

import (
	"bytes"
	"context"
	_ "embed"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/jmelahman/kanban/internal/systemone"
)

//go:embed fixtures.json
var defaultFixtures []byte

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, out, stderr io.Writer) error {
	flags := flag.NewFlagSet("decision", flag.ContinueOnError)
	flags.SetOutput(stderr)
	endpoint := flags.String("endpoint", "", "required local kev HTTP /v1/systemone endpoint (loopback, not port 7474)")
	model := flags.String("model", "", "required model/revision label for the report (does not select the model)")
	fixtures := flags.String("fixtures", "", "synthetic or redacted JSON fixtures (default: bundled suite)")
	rawThresholds := flags.String("thresholds", "0.5,0.7,0.9", "comma-separated probability thresholds")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || strings.TrimSpace(*model) == "" || *endpoint == "" {
		return errors.New("provide -model and -endpoint; see -help")
	}
	asker, err := systemone.NewFixtureKev(*endpoint)
	if err != nil {
		return err
	}
	thresholds, err := parseThresholds(*rawThresholds)
	if err != nil {
		return err
	}
	var input io.Reader = bytes.NewReader(defaultFixtures)
	if *fixtures != "" {
		f, err := os.Open(*fixtures)
		if err != nil {
			return err
		}
		defer f.Close()
		input = f
	}
	cases, err := loadFixtures(input)
	if err != nil {
		return err
	}
	sre, finished := evaluate(ctx, asker, cases)
	var report strings.Builder
	fmt.Fprintf(&report, "Decision eval: kev model=%q (operator-supplied label)\n", *model)
	writeReport(&report, thresholds, sre, finished)
	if _, err := io.WriteString(out, report.String()); err != nil {
		return err
	}
	if sre.failures()+finished.failures() != 0 {
		return errors.New("incomplete eval: one or more fixtures did not receive a usable model response")
	}
	return nil
}

func parseThresholds(raw string) ([]float64, error) {
	var thresholds []float64
	for part := range strings.SplitSeq(raw, ",") {
		p, err := strconv.ParseFloat(strings.TrimSpace(part), 64)
		if err != nil || !probability(p) || slices.Contains(thresholds, p) {
			return nil, fmt.Errorf("invalid or duplicate threshold %q (want distinct numbers in [0,1])", part)
		}
		thresholds = append(thresholds, p)
	}
	slices.Sort(thresholds)
	return thresholds, nil
}
