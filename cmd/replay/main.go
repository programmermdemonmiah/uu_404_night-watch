package main

import (
	"flag"
	"fmt"
	"os"
	"time"

	"nightwatch/internal/replay"
)

func main() {
	urlFlag := flag.String("url", "http://localhost:8080", "Night Watch base URL")
	fileFlag := flag.String("file", "testdata/Night_Watch_Night_0.json", "Path to night JSON file")
	staggerFlag := flag.Duration("stagger", 50*time.Millisecond, "Delay between requests of an out-of-order wave")
	flag.Parse()

	if err := replay.Run(*urlFlag, *fileFlag, *staggerFlag, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "REPLAY FAILED: %v\n", err)
		os.Exit(1)
	}
}
