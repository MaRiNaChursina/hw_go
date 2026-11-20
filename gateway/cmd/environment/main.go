package main

import (
	"fmt"
	"os"
	"runtime"
)

func main() {
	name := os.Getenv("USER")
	if name == "" {
		name = os.Getenv("USERNAME")
	}
	fmt.Printf("User: %s\nArguments: %q\nGo version: %s\n", name, os.Args[1:], runtime.Version())
}
