// Command sxf is the saxby-flow program: it installs the workflow into a
// repo and runs the phases of a delivery run.
package main

import (
	"fmt"
	"os"
)

// version is set at release time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	if len(os.Args) == 2 && os.Args[1] == "version" {
		fmt.Println(version)
		return
	}
	fmt.Fprintln(os.Stderr, "sxf: nothing is implemented yet")
	os.Exit(1)
}
