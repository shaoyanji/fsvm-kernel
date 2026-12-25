// Command fsvm-kernel ingests bit streams into the FSVM kernel.
package main

import "os"

var version = "0.1.0"

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
