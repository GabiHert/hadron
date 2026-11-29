//go:build !sherpa

package main

import "errors"

// kokoro without the sherpa build tag: every request fails, and Hadron falls back to say.
type kokoro struct{}

var errNotBuilt = errors.New("this build has no Kokoro voice: build hadron-tts with -tags sherpa (make tts)")

func (*kokoro) load(string, int) error                   { return errNotBuilt }
func (*kokoro) say(string, int, float64, string) error { return errNotBuilt }
func (*kokoro) close()                                  {}
