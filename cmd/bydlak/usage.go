package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"

	"github.com/bydlak-ai/bydlak/internal/usageledger"
)

const usageSyntax = "bydlak usage [--from YYYY-MM-DD] [--to YYYY-MM-DD] [--by all|repo|model|endpoint] [--repo ID] [--model ID] [--endpoint ID]"

func runUsage(w io.Writer, dir string, args []string) error {
	var q usageledger.Query
	fs := flag.NewFlagSet("usage", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fs.StringVar(&q.From, "from", "", "")
	fs.StringVar(&q.To, "to", "", "")
	fs.StringVar(&q.By, "by", "all", "")
	fs.StringVar(&q.Repo, "repo", "", "")
	fs.StringVar(&q.Model, "model", "", "")
	fs.StringVar(&q.Endpoint, "endpoint", "", "")
	if err := fs.Parse(args); errors.Is(err, flag.ErrHelp) {
		_, err = fmt.Fprintln(w, usageSyntax)
		return err
	} else if err != nil {
		return err
	}
	if fs.NArg() != 0 {
		return errors.New(usageSyntax)
	}
	l, err := usageledger.Open(dir)
	if err != nil {
		return err
	}
	defer func() { _ = l.Close() }()
	rows, err := l.Report(context.Background(), q)
	if err != nil {
		return err
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(rows)
}
