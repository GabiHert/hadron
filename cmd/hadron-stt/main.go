// Command hadron-stt is Hadron's speech-to-text worker. Hadron starts it when the user dictates
// and closes its stdin once it has been idle, so the model's memory is returned when it exits.
// Each request names a file of 16 kHz mono s16le audio; the reply is the text. Messages are
// length-prefixed JSON (internal/voice WriteFrame and ReadFrame). Build it with -tags whisper.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/GabiHert/hadron/internal/voice"
	"github.com/GabiHert/hadron/internal/whispercpp"
)

func main() {
	model := flag.String("model", "", "the whisper.cpp ggml model file")
	vad := flag.String("vad", "", "the Silero VAD model file (optional)")
	cpu := flag.Bool("cpu", false, "run on the CPU instead of Metal")
	flag.Parse()
	if *model == "" {
		fmt.Fprintln(os.Stderr, "hadron-stt: --model is required")
		os.Exit(2)
	}
	if err := serve(os.Stdin, os.Stdout, *model, *vad, !*cpu); err != nil {
		fmt.Fprintln(os.Stderr, "hadron-stt:", err)
		os.Exit(1)
	}
}

// serve answers requests until stdin closes. The model loads on the first request.
func serve(in io.Reader, out io.Writer, modelPath, vadPath string, gpu bool) error {
	r, w := bufio.NewReader(in), bufio.NewWriter(out)
	var m *whispercpp.Model
	defer func() {
		if m != nil {
			m.Close()
		}
	}()
	if vadPath != "" {
		if _, err := os.Stat(vadPath); err != nil {
			vadPath = ""
		}
	}
	for {
		var req voice.WorkerRequest
		if err := voice.ReadFrame(r, &req); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		reply := voice.WorkerReply{}
		if m == nil {
			loaded, err := whispercpp.Load(modelPath, gpu)
			if err != nil {
				reply.Error = err.Error()
			}
			m = loaded
		}
		if m != nil {
			pcm, err := os.ReadFile(req.PCMPath)
			if err != nil {
				reply.Error = err.Error()
			} else {
				lang := req.Language
				if lang == "" {
					lang = "en"
				}
				segs, err := m.Transcribe(voice.PCMToFloat(pcm), whispercpp.Params{Language: lang, VADModel: vadPath})
				if err != nil {
					reply.Error = err.Error()
				}
				var parts []string
				for _, s := range segs {
					parts = append(parts, strings.TrimSpace(s.Text))
				}
				reply.Text = strings.Join(parts, " ")
			}
		}
		if err := voice.WriteFrame(w, reply); err != nil {
			return err
		}
		if err := w.Flush(); err != nil {
			return err
		}
	}
}
