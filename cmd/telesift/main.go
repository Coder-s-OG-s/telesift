// Command telesift finds unused telemetry and generates policies to stop
// collecting it.
package main

import (
	"fmt"
	"os"

	"github.com/Coder-s-OG-s/telesift/internal/cli"
)

func main() {
	if err := cli.NewRootCommand().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "Error:", err)
		os.Exit(1)
	}
}
