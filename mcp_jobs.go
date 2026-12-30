package main

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"runtime/debug"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Apps give up on a call after a minute or less, and a folder takes longer. A
// slow tool therefore works as a job: a call that is not finished in time
// answers with the job's id, and job_status has the result later.

const (
	// answerAfter stays well under the time after which apps give up.
	answerAfter     = 25 * time.Second
	maxActiveJobs   = 6
	maxFinishedJobs = 20
)

const (
	jobRunning  = "running"
	jobStopping = "stopping"
	jobDone     = "done"
	jobFailed   = "failed"
	jobStopped  = "stopped"
)

type jobStatus struct {
	ID             string    `json:"id"`
	Tool           string    `json:"tool"`
	State          string    `json:"state" jsonschema:"running, stopping, done, failed or stopped; the last three are final"`
	Done           int       `json:"done,omitempty" jsonschema:"videos dealt with so far"`
	Total          int       `json:"total,omitempty"`
	Message        string    `json:"message,omitempty" jsonschema:"what it is doing"`
	StartedAt      string    `json:"started_at"`
	ElapsedSeconds int       `json:"elapsed_seconds"`
	Result         any       `json:"result,omitempty" jsonschema:"the tool's own answer, once it is there"`
	Error          *mcpError `json:"error,omitempty"`
}

// jobField is part of every slow tool's answer.
type jobField struct {
	Job *jobStatus `json:"job,omitempty" jsonschema:"set when the work goes on in the background: everything else here is empty then, and job_status has the result"`
}

func (f *jobField) goesOn(s *jobStatus) { f.Job = s }

type mcpJob struct {
	id, tool string
	ctx      context.Context
	cancel   context.CancelFunc
	over     chan struct{} // closed when result and err are final

	mu          sync.Mutex
	alone       bool // no call waits for it
	stopped     bool
	done, total int
	message     string
	started     time.Time
	ended       time.Time
	result      any
	err         *mcpError
}

type jobKey struct{}

func (j *mcpJob) report(done, total float64, message string) (alone bool) {
	j.mu.Lock()
	defer j.mu.Unlock()
	if total > 0 {
		j.done, j.total = int(done), int(total)
	}
	j.message = message
	return j.alone
}

func (j *mcpJob) view(withResult bool) *jobStatus {
	j.mu.Lock()
	defer j.mu.Unlock()
	s := &jobStatus{ID: j.id, Tool: j.tool, State: jobRunning, Done: j.done, Total: j.total, Message: j.message,
		StartedAt: j.started.UTC().Format(time.RFC3339), Error: j.err}
	end := j.ended
	switch {
	case end.IsZero():
		end = time.Now()
		if j.stopped {
			s.State = jobStopping
		}
	case j.err != nil && j.err.Code != codeInterrupted:
		s.State = jobFailed
	case j.err != nil || (j.stopped && cutShort(j.result)):
		s.State = jobStopped
	default:
		s.State = jobDone
	}
	if !j.ended.IsZero() {
		s.Message = ""
	}
	s.ElapsedSeconds = int(end.Sub(j.started).Seconds())
	if withResult {
		s.Result = j.result
	}
	return s
}

// partial is a result that says how far the work got.
type partial interface {
	cutShort() bool
	achieved() string
}

func cutShort(result any) bool {
	p, ok := result.(partial)
	return ok && p.cutShort()
}

type mcpJobs struct {
	ctx    context.Context // ends with the server, and every job with it
	cancel context.CancelFunc
	prefix string
	wg     sync.WaitGroup

	mu     sync.Mutex
	last   int
	active []*mcpJob
	listed []*mcpJob // those that outlived their call, oldest first
}

func newMCPJobs() *mcpJobs {
	ctx, cancel := context.WithCancel(context.Background())
	// An id from an earlier server must not name a job of this one.
	return &mcpJobs{ctx: ctx, cancel: cancel, prefix: strings.ToLower(rand.Text()[:6])}
}

func (r *mcpJobs) begin(ctx context.Context, tool string) (*mcpJob, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.ctx.Err() != nil {
		return nil, &mcpError{Code: codeInterrupted, Message: "the server is closing"}
	}
	if len(r.active) >= maxActiveJobs {
		return nil, &mcpError{Code: "busy", Message: fmt.Sprintf("%d jobs are running or waiting already; try again when one has ended", len(r.active))}
	}
	r.last++
	j := &mcpJob{id: fmt.Sprintf("%s-%d", r.prefix, r.last), tool: tool, over: make(chan struct{}), started: time.Now()}
	j.ctx, j.cancel = context.WithCancel(context.WithValue(context.WithoutCancel(ctx), jobKey{}, j))
	context.AfterFunc(r.ctx, j.cancel)
	r.active = append(r.active, j)
	r.wg.Add(1)
	return j, nil
}

func (r *mcpJobs) end(j *mcpJob, result any, err *mcpError) {
	j.mu.Lock()
	j.result, j.err, j.ended = result, err, time.Now()
	j.mu.Unlock()
	j.cancel()
	r.mu.Lock()
	defer r.mu.Unlock()
	r.active = slices.DeleteFunc(r.active, func(x *mcpJob) bool { return x == j })
	r.trim()
	close(j.over)
	r.wg.Done()
}

// trim forgets the oldest finished jobs.
func (r *mcpJobs) trim() {
	finished := len(r.listed)
	for _, j := range r.listed {
		if slices.Contains(r.active, j) {
			finished--
		}
	}
	r.listed = slices.DeleteFunc(r.listed, func(j *mcpJob) bool {
		if finished <= maxFinishedJobs || slices.Contains(r.active, j) {
			return false
		}
		finished--
		return true
	})
}

// leave lets the job go on without the call that started it.
func (r *mcpJobs) leave(j *mcpJob) *jobStatus {
	r.mu.Lock()
	r.listed = append(r.listed, j)
	r.mu.Unlock()
	j.mu.Lock()
	j.alone = true
	j.mu.Unlock()
	return j.view(false)
}

func (r *mcpJobs) find(id string) (*mcpJob, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, j := range r.listed {
		if j.id == id {
			return j, nil
		}
	}
	return nil, &mcpError{Code: "not_found", Message: fmt.Sprintf(
		"no such job: jobs end with the server, and only the last %d finished ones are kept; job_status without an id lists them", maxFinishedJobs)}
}

// close stops every job, waits for them and says what they had finished.
func (r *mcpJobs) close(wait time.Duration) []string {
	r.mu.Lock()
	r.cancel()
	active := slices.Clone(r.active)
	r.mu.Unlock()
	all := make(chan struct{})
	go func() { r.wg.Wait(); close(all) }()
	select {
	case <-all:
	case <-time.After(wait):
	}
	var out []string
	for _, j := range active {
		j.mu.Lock()
		s := "not finished"
		if p, ok := j.result.(partial); ok {
			s = p.achieved()
		}
		j.mu.Unlock()
		out = append(out, j.tool+" was stopped: "+s)
	}
	return out
}

// addSlowTool registers a tool that works as a job.
func addSlowTool[In, Out any, P interface {
	*Out
	goesOn(*jobStatus)
}](s *mcp.Server, m *mcpServer, t *mcp.Tool, h func(context.Context, *mcp.CallToolRequest, In) (Out, error)) {
	addMCPTool(s, m, t, func(ctx context.Context, req *mcp.CallToolRequest, in In) (Out, error) {
		var zero Out
		j, err := m.jobs.begin(ctx, t.Name)
		if err != nil {
			return zero, err
		}
		go func() {
			result, err := runJob(j.ctx, m, t.Name, func(ctx context.Context) (Out, error) { return h(ctx, req, in) })
			if err != nil {
				m.jobs.end(j, nil, m.explain(j.ctx, err))
				return
			}
			m.jobs.end(j, result, nil)
		}()
		var late <-chan time.Time
		if m.cfg.offers(toolJobStatus) {
			timer := time.NewTimer(m.cfg.patience())
			defer timer.Stop()
			late = timer.C
		}
		select {
		case <-j.over:
		case <-ctx.Done():
			j.cancel()
			<-j.over
		case <-late:
			var out Out
			P(&out).goesOn(m.jobs.leave(j))
			return out, nil
		}
		if j.err != nil {
			return zero, j.err
		}
		return j.result.(Out), nil
	})
}

// runJob keeps a panic from ending the server: nothing else recovers in a
// goroutine.
func runJob[Out any](ctx context.Context, m *mcpServer, tool string, work func(context.Context) (Out, error)) (out Out, err error) {
	defer func() {
		if r := recover(); r != nil {
			fmt.Fprintln(os.Stderr, m.redact(fmt.Sprintf("moandrop mcp: %s panicked: %v\n%s", tool, r, debug.Stack())))
			var zero Out
			out, err = zero, errInternal
		}
	}()
	if out, err = work(ctx); err != nil {
		return out, err
	}
	return polish(m, tool, out)
}

var errInternal = &mcpError{Code: "internal", Message: "the tool failed unexpectedly"}

func (c mcpConfig) patience() time.Duration {
	if c.answerAfter > 0 {
		return c.answerAfter
	}
	return answerAfter
}

type jobStatusInput struct {
	ID          string `json:"id,omitempty" jsonschema:"the job; without it all jobs are listed, newest first, without their results"`
	WaitSeconds int    `json:"wait_seconds,omitempty" jsonschema:"with id: answer when the job has ended, or after this many seconds, at most 25 (default 0)"`
}

type jobStatusOutput struct {
	Job  *jobStatus  `json:"job,omitempty"`
	Jobs []jobStatus `json:"jobs,omitzero"`
}

func (m *mcpServer) jobStatus(ctx context.Context, _ *mcp.CallToolRequest, in jobStatusInput) (jobStatusOutput, error) {
	if in.ID == "" {
		m.jobs.mu.Lock()
		listed := slices.Clone(m.jobs.listed)
		m.jobs.mu.Unlock()
		out := jobStatusOutput{Jobs: []jobStatus{}}
		for _, j := range slices.Backward(listed) {
			out.Jobs = append(out.Jobs, *j.view(false))
		}
		return out, nil
	}
	j, err := m.jobs.find(in.ID)
	if err != nil {
		return jobStatusOutput{}, err
	}
	if in.WaitSeconds > 0 {
		select {
		case <-j.over:
		case <-ctx.Done():
			return jobStatusOutput{}, ctx.Err()
		case <-time.After(min(time.Duration(min(in.WaitSeconds, 60))*time.Second, answerAfter)):
		}
	}
	return jobStatusOutput{Job: j.view(true)}, nil
}

type stopJobInput struct {
	ID string `json:"id" jsonschema:"the job to stop"`
}

type stopJobOutput struct {
	Job *jobStatus `json:"job"`
}

func (m *mcpServer) stopJob(_ context.Context, _ *mcp.CallToolRequest, in stopJobInput) (stopJobOutput, error) {
	j, err := m.jobs.find(in.ID)
	if err != nil {
		return stopJobOutput{}, err
	}
	j.mu.Lock()
	if j.ended.IsZero() {
		j.stopped = true
	}
	j.mu.Unlock()
	j.cancel()
	return stopJobOutput{Job: j.view(false)}, nil
}

const codeInterrupted = "interrupted"

// interrupted reports a cancelled wait in the words of a tool.
func interrupted(ctx context.Context) error {
	if ctx.Err() == nil {
		return nil
	}
	return errors.Join(&mcpError{Code: codeInterrupted, Message: "the call was cancelled"}, ctx.Err())
}
