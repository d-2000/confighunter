package main

import (
	"fmt"
	"io"
	"os"
)

func main() {
	path := os.Getenv("CONFIG_ENCRYPTION_KEYS_FILE")
	if path == "" {
		fmt.Fprintln(os.Stderr, "CONFIG_ENCRYPTION_KEYS_FILE is required")
		os.Exit(1)
	}

	info, err := os.Lstat(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "inspect keyring: %v\n", err)
		os.Exit(1)
	}
	if !info.Mode().IsRegular() {
		fmt.Fprintln(os.Stderr, "keyring must be a regular file")
		os.Exit(1)
	}

	file, err := os.Open(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "open keyring: %v\n", err)
		os.Exit(1)
	}
	defer file.Close()

	if _, err := io.Copy(os.Stdout, file); err != nil {
		fmt.Fprintf(os.Stderr, "write keyring: %v\n", err)
		os.Exit(1)
	}
}
