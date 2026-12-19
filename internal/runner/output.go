package runner

import (
	"io"
	"os"
	"reflect"

	"github.com/podhmo/zuru/internal/events"
)

// outputFacade is the script-visible os.Stdout/os.Stderr replacement. It
// keeps the *os.File API shape while routing byte writes into JSONL events.
type outputFacade struct {
	*os.File
	emitter *events.Emitter
	stream  string
}

func newOutputFacade(file *os.File, emitter *events.Emitter, stream string) *outputFacade {
	return &outputFacade{File: file, emitter: emitter, stream: stream}
}

func (w *outputFacade) Write(p []byte) (int, error) {
	if len(p) != 0 {
		w.emitter.Emit("script.output", map[string]any{"stream": w.stream, "text": string(p)})
	}
	return len(p), nil
}

func (w *outputFacade) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

func (w *outputFacade) ReadFrom(r io.Reader) (int64, error) {
	return io.Copy(struct{ io.Writer }{w}, r)
}

func (w *outputFacade) APIType() reflect.Type { return reflect.TypeFor[*os.File]() }
func (w *outputFacade) UnwrapHost() any       { return w.File }
