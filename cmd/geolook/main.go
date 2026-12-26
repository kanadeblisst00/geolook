package main

import (
	"os"

	"github.com/kanadeblisst00/geolook/internal/cli"
)

func main() {
	os.Exit(cli.Run(os.Args[1:]))
}
