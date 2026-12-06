package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"runtime"
	"text/tabwriter"

	"yubi-challenge/src/bond"
)

const maxInputBytes = 16 << 20

func main() {
	if err := run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr); err != nil {
		fmt.Fprintf(os.Stderr, "bondquote: %v\n", err)
		os.Exit(1)
	}
}

func run(args []string, input io.Reader, output, diagnostic io.Writer) error {
	flags := flag.NewFlagSet("bondquote", flag.ContinueOnError)
	flags.SetOutput(diagnostic)
	inputPath := flags.String("in", "-", "path to a portfolio JSON document, or - for stdin")
	format := flags.String("format", "json", "output format: json or table")
	workers := flags.Int("jobs", min(8, runtime.GOMAXPROCS(0)), "number of pricing workers (1–64)")
	details := flags.Bool("cash-flows", false, "include unpaid cash-flow details in JSON")
	if err := flags.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if flags.NArg() != 0 || (*format != "json" && *format != "table") {
		return fmt.Errorf("expected flags only and an output format of json or table")
	}
	if *details && *format == "table" {
		return fmt.Errorf("-cash-flows requires -format json")
	}
	if *inputPath != "-" {
		file, err := os.Open(*inputPath)
		if err != nil {
			return err
		}
		defer file.Close()
		input = file
	}
	batch, err := decodeBatch(input)
	if err != nil {
		return err
	}
	results, err := bond.EvaluateBatch(batch, *workers, *details)
	if err != nil {
		return err
	}
	if *format == "table" {
		return writeTable(output, results)
	}
	encoder := json.NewEncoder(output)
	encoder.SetIndent("", "  ")
	return encoder.Encode(struct {
		Results []bond.Result `json:"results"`
	}{Results: results})
}

func decodeBatch(input io.Reader) (bond.Batch, error) {
	data, err := io.ReadAll(io.LimitReader(input, maxInputBytes+1))
	if err != nil {
		return bond.Batch{}, fmt.Errorf("read portfolio: %w", err)
	}
	if len(data) > maxInputBytes {
		return bond.Batch{}, fmt.Errorf("portfolio exceeds the 16 MiB input limit")
	}
	var batch bond.Batch
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&batch); err != nil {
		return bond.Batch{}, fmt.Errorf("decode portfolio: %w", err)
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return bond.Batch{}, fmt.Errorf("expected one JSON document")
	}
	return batch, nil
}

func writeTable(output io.Writer, results []bond.Result) error {
	table := tabwriter.NewWriter(output, 0, 4, 3, ' ', 0)
	fmt.Fprintln(table, "BOND\tSETTLEMENT\tCLEAN\tDIRTY\tACCRUED\tYIELD\tDV01/100\tDEMAND UNITS")
	for _, result := range results {
		quote := result.Quote
		yield, quantity := "curve", "—"
		if quote.Yield != nil {
			yield = fmt.Sprintf("%.5f%%", 100**quote.Yield)
		}
		if result.Demand != nil {
			quantity = fmt.Sprintf("%.2f", result.Demand.Quantity)
		}
		fmt.Fprintf(table, "%s\t%s\t%.6f\t%.6f\t%+.6f\t%s\t%.6f\t%s\n",
			result.ID, quote.SettlementDate, quote.CleanPrice, quote.DirtyPrice, quote.AccruedPer100,
			yield, quote.Risk.DV01Per100, quantity)
	}
	return table.Flush()
}
