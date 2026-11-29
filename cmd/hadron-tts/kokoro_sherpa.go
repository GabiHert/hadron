//go:build sherpa

package main

import (
	"errors"
	"path/filepath"
	"strings"

	sherpa "github.com/k2-fsa/sherpa-onnx-go/sherpa_onnx"
)

// kokoro is the loaded model. Adapted from quant's sherpaengine (MIT, see NOTICE.md).
type kokoro struct{ tts *sherpa.OfflineTts }

func (k *kokoro) load(dir string, threads int) error {
	if k.tts != nil {
		return nil
	}
	lex := filepath.Join(dir, "lexicon-us-en.txt") + "," + filepath.Join(dir, "lexicon-zh.txt")
	cfg := sherpa.OfflineTtsConfig{
		Model: sherpa.OfflineTtsModelConfig{
			Kokoro: sherpa.OfflineTtsKokoroModelConfig{
				Model:   filepath.Join(dir, "model.int8.onnx"),
				Voices:  filepath.Join(dir, "voices.bin"),
				Tokens:  filepath.Join(dir, "tokens.txt"),
				DataDir: filepath.Join(dir, "espeak-ng-data"),
				DictDir: filepath.Join(dir, "dict"),
				Lexicon: lex,
				Lang:    "en-us",
			},
			NumThreads: threads,
			Provider:   "cpu",
		},
		MaxNumSentences: 1,
	}
	k.tts = sherpa.NewOfflineTts(&cfg)
	if k.tts == nil {
		return errors.New("could not load the voice model")
	}
	return nil
}

func (k *kokoro) say(text string, speaker int, speed float64, out string) error {
	if strings.TrimSpace(text) == "" {
		return errors.New("empty text")
	}
	if speed <= 0 {
		speed = 1
	}
	a := k.tts.Generate(text, speaker, float32(speed))
	if a == nil || len(a.Samples) == 0 {
		return errors.New("the voice made no audio")
	}
	if !a.Save(out) {
		return errors.New("could not write the audio")
	}
	return nil
}

func (k *kokoro) close() {
	if k.tts != nil {
		sherpa.DeleteOfflineTts(k.tts)
		k.tts = nil
	}
}
