package main

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/Anastylosis/shared/jobs"
	"github.com/Anastylosis/shared/mcpserve"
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

type slowKey struct{}

// slowCall is what the work of a slow tool reports to, in its context.
type slowCall struct {
	job  *jobs.Job
	tell func(message string, done, total int) // nil if the app does not want to know
}

func statusOf(v jobs.View, withResult bool) *jobStatus {
	s := &jobStatus{ID: v.ID, Tool: v.Kind, State: string(v.State), Done: v.Done, Total: v.Total, Message: v.Doing,
		StartedAt: v.Started.UTC().Format(time.RFC3339), ElapsedSeconds: int(v.Elapsed.Seconds())}
	if !v.State.Final() {
		return s
	}
	s.Message = ""
	if v.Told != nil && cutShort(v.Result) {
		s.State = string(jobs.Stopped)
	}
	var p *jobs.PanicError
	if errors.As(v.Err, &p) {
		s.Error = errInternal
	} else {
		errors.As(v.Err, &s.Error)
	}
	if withResult {
		s.Result = v.Result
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

// findJob is a job that outlived its call.
func (m *mcpServer) findJob(id string) (*jobs.Job, error) {
	j, err := m.jobs.Find(id)
	if err != nil {
		return nil, &mcpError{Code: "not_found", Message: fmt.Sprintf(
			"no such job: jobs end with the server, and only the last %d finished ones are kept; job_status without an id lists them", maxFinishedJobs)}
	}
	return j, nil
}

// close stops every job. closed says afterwards what they had finished.
func (m *mcpServer) close() <-chan struct{} {
	m.closingMu.Lock()
	for _, v := range slices.Backward(m.jobs.List()) {
		if j, err := m.jobs.Find(v.ID); err == nil && !v.State.Final() {
			m.closing = append(m.closing, j)
		}
	}
	m.closingMu.Unlock()
	return m.jobs.Close()
}

func (m *mcpServer) closed() []string {
	m.closingMu.Lock()
	defer m.closingMu.Unlock()
	var out []string
	for _, j := range m.closing {
		v := j.View()
		if v.Told == nil { // it ended by itself just then
			continue
		}
		s := "not finished"
		if p, ok := v.Result.(partial); ok {
			s = p.achieved()
		}
		out = append(out, v.Kind+" was stopped: "+s)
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
		waits, answered := context.WithCancel(ctx)
		defer answered()
		tell := mcpserve.Progress(waits, req)
		j, err := m.jobs.Run(ctx, t.Name, jobs.Spec{}, jobs.Patience{Most: m.cfg.patience()}, func(ctx context.Context, j *jobs.Job) (any, error) {
			out, err := h(context.WithValue(ctx, slowKey{}, slowCall{j, tell}), req, in)
			if err == nil {
				out, err = polish(m, t.Name, out)
			}
			if err != nil {
				return nil, m.explain(ctx, err)
			}
			return out, nil
		})
		var full *jobs.FullError
		switch {
		case errors.As(err, &full):
			return zero, &mcpError{Code: "busy", Message: fmt.Sprintf("%d jobs are running or waiting already; try again when one has ended", len(full.Jobs))}
		case errors.Is(err, jobs.ErrClosed):
			return zero, &mcpError{Code: codeInterrupted, Message: "the server is closing"}
		case err != nil:
			return zero, err
		}
		v := j.View()
		if !v.State.Final() {
			var out Out
			P(&out).goesOn(statusOf(v, false))
			return out, nil
		}
		if v.Err != nil {
			return zero, v.Err
		}
		return v.Result.(Out), nil
	})
}

var errInternal = &mcpError{Code: "internal", Message: "the tool failed unexpectedly"}

// patience is how long a call waits for its job: to the end if there is no
// other way to the result.
func (c mcpConfig) patience() time.Duration {
	switch {
	case !c.offers(toolJobStatus):
		return math.MaxInt64
	case c.answerAfter > 0:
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
		out := jobStatusOutput{Jobs: []jobStatus{}}
		for _, v := range m.jobs.List() {
			out.Jobs = append(out.Jobs, *statusOf(v, false))
		}
		return out, nil
	}
	j, err := m.findJob(in.ID)
	if err != nil {
		return jobStatusOutput{}, err
	}
	if in.WaitSeconds > 0 {
		most := min(time.Duration(min(in.WaitSeconds, 60))*time.Second, answerAfter)
		if err := m.jobs.Wait(ctx, j, jobs.Patience{Most: most}); err != nil {
			return jobStatusOutput{}, err
		}
	}
	return jobStatusOutput{Job: statusOf(j.View(), true)}, nil
}

type stopJobInput struct {
	ID string `json:"id" jsonschema:"the job to stop"`
}

type stopJobOutput struct {
	Job *jobStatus `json:"job"`
}

func (m *mcpServer) stopJob(_ context.Context, _ *mcp.CallToolRequest, in stopJobInput) (stopJobOutput, error) {
	j, err := m.findJob(in.ID)
	if err != nil {
		return stopJobOutput{}, err
	}
	m.jobs.Stop(j)
	return stopJobOutput{Job: statusOf(j.View(), false)}, nil
}

const codeInterrupted = "interrupted"

// interrupted reports a cancelled wait in the words of a tool.
func interrupted(ctx context.Context) error {
	if ctx.Err() == nil {
		return nil
	}
	return errors.Join(&mcpError{Code: codeInterrupted, Message: "the call was cancelled"}, ctx.Err())
}
