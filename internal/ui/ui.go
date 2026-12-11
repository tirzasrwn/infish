// Package ui serves a loopback-only editor for the stored cURLs.
package ui

import "errors"

type Options struct {
	Addr   string
	NoOpen bool
	Dir    string
}

func Serve(o Options) error { return errors.New("not implemented") }
