package main

import (
	"fmt"
	"os"

	"fileclean/internal/app"
)

func main() {
	if err := app.Run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "fileclean:", err)
		os.Exit(1)
	}
}
