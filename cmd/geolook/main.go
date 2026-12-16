package main

import (
	"os"

	"github.com/aigclink/geolook/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:]))
}
