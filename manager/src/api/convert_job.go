package api

import (
	"fmt"
	"net/http"
	"sync"
	"time"
)

// The conversion, while it is running.
//
// It takes tens of minutes on a real world, so the page has to be able to ask how far it has
// got and to stop it. Both of those need the state to live somewhere the request that
// started it does not: the conversion runs in one goroutine, and the questions come in on
// others.
type convertJob struct {
	mu sync.Mutex

	Running bool `json:"running"`
	// "convert" or "measure": the page shows a save that does not exist yet while a
	// conversion runs, and must not do that for a re-measurement of a save that does.
	Kind     string            `json:"kind,omitempty"`
	Save     string            `json:"save"`
	Server   string            `json:"server,omitempty"`
	Index    int               `json:"index"`
	Total    int               `json:"total"`
	Surface  string            `json:"surface,omitempty"`
	Phase    string            `json:"phase,omitempty"`
	Entities int               `json:"entities"`
	Chunks   int               `json:"chunks"`
	Done     []string          `json:"done"`
	Sizes    map[string]int64  `json:"sizes,omitempty"`
	Failed   map[string]string `json:"failed,omitempty"`
	Error    string            `json:"error,omitempty"`
	Started  time.Time         `json:"started,omitempty"`
	Finished time.Time         `json:"finished,omitempty"`
	// What the conversion is doing, in order and in the manager's own words: "making
	// nauvisless save", "spawning nauvis", "destroying gleba", ... It is what the page shows
	// while it runs, so a long job is legible rather than just a spinner.
	Steps []string `json:"steps,omitempty"`

	cancel bool
}

var conversion = &convertJob{}

func (j *convertJob) start(save string, total int) {
	j.mu.Lock()
	defer j.mu.Unlock()

	// Field by field, and never `*j = convertJob{...}`: that copies the mutex that is
	// currently held, so the deferred Unlock unlocks a fresh one -- "unlock of unlocked
	// mutex", which is fatal, and which killed the manager mid-request and answered the
	// conversion with an empty reply in 28 milliseconds.
	j.Running = true
	j.Kind = "convert"
	j.Save = save
	j.Total = total
	j.Index, j.Entities, j.Chunks = 0, 0, 0
	j.Server, j.Surface, j.Phase, j.Error = "", "", "", ""
	j.Done = []string{}
	j.Failed = map[string]string{}
	j.Steps = []string{}
	j.Started = time.Now()
	j.Finished = time.Time{}
	j.cancel = false
}

// isRunning is what the lock asks.
func (j *convertJob) isRunning() bool {
	j.mu.Lock()
	defer j.mu.Unlock()

	return j.Running
}

// startKind is start, for a job that is not a conversion. The lock and the step log are
// the same either way; only the label on the page differs.
func (j *convertJob) startKind(kind, save string, total int) {
	j.start(save, total)
	j.mu.Lock()
	defer j.mu.Unlock()
	j.Kind = kind
}

func (j *convertJob) at(node, surface, phase string, index int, entities, chunks int) {
	j.mu.Lock()
	defer j.mu.Unlock()

	j.Server, j.Surface, j.Phase = node, surface, phase
	j.Index, j.Entities, j.Chunks = index, entities, chunks
}

// step records one timestamped line of what the conversion is actually doing, for the page.
// Bounded: a long conversion reports progress every few seconds, and an unbounded log is its
// own problem.
func (j *convertJob) step(format string, args ...any) {
	j.mu.Lock()
	defer j.mu.Unlock()

	line := "[" + time.Now().Format("15:04:05") + "] " + fmt.Sprintf(format, args...)
	j.Steps = append(j.Steps, line)
	if len(j.Steps) > 400 {
		j.Steps = j.Steps[len(j.Steps)-400:]
	}
}

// converted records a server that finished, and how big the save it produced is: the
// manager holds those bytes for a moment, so it knows something the archive cannot say yet.
func (j *convertJob) converted(node string, size int64) {
	j.mu.Lock()
	defer j.mu.Unlock()

	j.Done = append(j.Done, node)
	if j.Sizes == nil {
		j.Sizes = map[string]int64{}
	}
	j.Sizes[node] = size
}

func (j *convertJob) failed(node string, err error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	if j.Failed == nil {
		j.Failed = map[string]string{}
	}
	j.Failed[node] = err.Error()
}

func (j *convertJob) finish(err error) {
	j.mu.Lock()
	defer j.mu.Unlock()

	j.Running = false
	j.Finished = time.Now()
	j.Server, j.Surface, j.Phase = "", "", ""
	if err != nil {
		j.Error = err.Error()
	}
}

// cancelled is asked between steps: a conversion of a real world is long enough that being
// unable to stop it is its own defect.
func (j *convertJob) cancelled() bool {
	j.mu.Lock()
	defer j.mu.Unlock()

	return j.cancel
}

// server is which server the conversion is on, for telling it to stop.
func (j *convertJob) server() string {
	j.mu.Lock()
	defer j.mu.Unlock()

	return j.Server
}

func (j *convertJob) cancelRun() {
	j.mu.Lock()
	defer j.mu.Unlock()

	j.cancel = true
}

// snapshot is what the status endpoint answers with.
func (j *convertJob) snapshot() map[string]any {
	j.mu.Lock()
	defer j.mu.Unlock()

	done := make([]string, len(j.Done))
	copy(done, j.Done)

	steps := make([]string, len(j.Steps))
	copy(steps, j.Steps)

	return map[string]any{
		"running":  j.Running,
		"kind":     j.Kind,
		"save":     j.Save,
		"server":   j.Server,
		"surface":  j.Surface,
		"phase":    j.Phase,
		"index":    j.Index,
		"total":    j.Total,
		"entities": j.Entities,
		"chunks":   j.Chunks,
		"done":     done,
		"steps":    steps,
		"sizes":    j.Sizes,
		"failed":   j.Failed,
		"error":    j.Error,
		"started":  j.Started,
		"finished": j.Finished,
	}
}

// ConvertStatusHandler answers how far the conversion has got, and whether it is still going.
func ConvertStatusHandler(w http.ResponseWriter, r *http.Request) {
	WriteResponse(w, conversion.snapshot())
}

// ConvertCancelHandler stops it. The flag is read between the strip's steps, so it lands
// within a tick rather than at the end of the world.
func ConvertCancelHandler(w http.ResponseWriter, r *http.Request) {
	// One flag is enough now: the conversion runs in the manager's own Factorio, the runner
	// asks between steps, and stopping it means killing the process it started.
	conversion.cancelRun()
	WriteResponse(w, map[string]any{"cancelling": true})
}
