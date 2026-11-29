// Command floatlab-catalog-sanitize adapts one app template from stdin.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/floatlab/floatlab-core/pkg/compose"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, input io.Reader, output, diagnostics io.Writer) int {
	if len(args) != 1 {
		fmt.Fprintln(diagnostics, "usage: floatlab-catalog-sanitize WORKLOAD_NAME < compose.yaml")
		return 1
	}
	source, err := io.ReadAll(io.LimitReader(input, compose.MaxCatalogComposeSize+1))
	if err != nil {
		fmt.Fprintf(diagnostics, "%q: read Compose: %v\n", args[0], err)
		return 1
	}
	result, err := compose.SanitizeCatalogCompose(args[0], source)
	if err != nil {
		fmt.Fprintf(diagnostics, "skipped %q: %q\n", args[0], err.Error())
		return 2
	}
	if _, err := output.Write(result); err != nil {
		fmt.Fprintf(diagnostics, "%q: write Compose: %v\n", args[0], err)
		return 1
	}
	return 0
}
