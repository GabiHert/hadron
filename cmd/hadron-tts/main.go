// Command hadron-tts is Hadron's own Kokoro voice: a worker that Hadron starts on the first line
// it speaks and stops once idle, so the model's memory (about 350 MB) is returned. Each request
// is a line of text and a speaker; the reply names a WAV file the worker wrote. Messages are
// length-prefixed JSON (internal/voice WriteFrame and ReadFrame). Build it with -tags sherpa.
package main

import (
	"bufio"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"

	"github.com/GabiHert/hadron/internal/voice"
)

func main() {
	dir := flag.String("model", "", "the Kokoro model folder (kokoro-int8-multi-lang-v1_0)")
	threads := flag.Int("threads", 2, "CPU threads")
	flag.Parse()
	if *dir == "" {
		fmt.Fprintln(os.Stderr, "hadron-tts: --model is required")
		os.Exit(2)
	}
	if err := serve(os.Stdin, os.Stdout, *dir, *threads); err != nil {
		fmt.Fprintln(os.Stderr, "hadron-tts:", err)
		os.Exit(1)
	}
}

// serve answers requests until stdin closes. The model loads on the first request.
func serve(in io.Reader, out io.Writer, dir string, threads int) error {
	r, w := bufio.NewReader(in), bufio.NewWriter(out)
	var k kokoro
	defer k.close()
	for {
		var req voice.TTSRequest
		if err := voice.ReadFrame(r, &req); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
		reply := voice.TTSReply{}
		if err := k.load(dir, threads); err != nil {
			reply.Error = err.Error()
		} else if err := k.say(req.Text, req.Speaker, req.Speed, req.Out); err != nil {
			reply.Error = err.Error()
		}
		if err := voice.WriteFrame(w, reply); err != nil {
			return err
		}
		if err := w.Flush(); err != nil {
			return err
		}
	}
}
