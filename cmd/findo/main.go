package main

import (
	"fmt"
	"os"

	"findo/internal/app"
)

func main() {
	if err := app.Run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "findo:", err)
		os.Exit(1)
	}
}
