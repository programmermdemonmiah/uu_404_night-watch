package main

import (
	"flag"
	"fmt"
	"os"
)

func main() {
	urlFlag := flag.String("url", "http://localhost:8080", "Night Watch base URL")
	fileFlag := flag.String("file", "testdata/Night_Watch_Night_0.json", "Path to night JSON file")
	flag.Parse()

	if *urlFlag == "" || *fileFlag == "" {
		fmt.Fprintln(os.Stderr, "both -url and -file are required")
		os.Exit(2)
	}
}
