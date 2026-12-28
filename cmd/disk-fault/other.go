//go:build !linux

package main

import "errors"

func run(string, string, int64) (string, error) {
	return "", errors.New("it runs only on Linux")
}
