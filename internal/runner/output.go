package runner

import (
	"io"
	"os"
	"reflect"

	"github.com/podhmo/minigo"
	"github.com/podhmo/minigo/runtime"
	"github.com/podhmo/zuru/internal/events"
)

// outputFacade is the script-visible os.Stdout/os.Stderr replacement. It
// keeps the *os.File API shape while routing byte writes into JSONL events.
type outputFacade struct {
	*os.File
	emitter     *events.Emitter
	stream      string
	taskContext func(*runtime.Task) (spanID, parentSpanID, task string)
}

func newOutputFacade(file *os.File, emitter *events.Emitter, stream string, taskContext func(*runtime.Task) (string, string, string)) *outputFacade {
	return &outputFacade{File: file, emitter: emitter, stream: stream, taskContext: taskContext}
}

func (w *outputFacade) Write(p []byte) (int, error) {
	if len(p) != 0 {
		w.emitter.Emit("script.output", map[string]any{"stream": w.stream, "text": string(p)})
	}
	return len(p), nil
}

// WriteTask implements minigo's optional task-aware output writer surface.
func (w *outputFacade) WriteTask(task *runtime.Task, p []byte) (int, error) {
	if len(p) != 0 {
		data := map[string]any{"stream": w.stream, "text": string(p)}
		if w.taskContext != nil {
			spanID, parentSpanID, taskName := w.taskContext(task)
			w.emitter.EmitContext("script.output", spanID, parentSpanID, taskName, data)
		} else {
			w.emitter.Emit("script.output", data)
		}
	}
	return len(p), nil
}

func (w *outputFacade) WriteString(s string) (int, error) {
	return w.Write([]byte(s))
}

func (w *outputFacade) ReadFrom(r io.Reader) (int64, error) {
	return io.Copy(struct{ io.Writer }{w}, r)
}

var _ minigo.TaskOutputWriter = (*outputFacade)(nil)

func (w *outputFacade) APIType() reflect.Type { return reflect.TypeFor[*os.File]() }
func (w *outputFacade) UnwrapHost() any       { return w.File }
