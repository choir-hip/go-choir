//go:build !unix

package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "choir-handoff: unix only")
	os.Exit(2)
}
