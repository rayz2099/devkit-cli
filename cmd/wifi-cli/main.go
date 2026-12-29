package main

import (
	"fmt"
	"os"

	"git.internal.linran.top/linran/devkit-cli/internal/wifi"
)

func main() {
	if err := wifi.Command().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
