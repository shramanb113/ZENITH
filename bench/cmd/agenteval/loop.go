package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/anthropics/anthropic-sdk-go/v2"
)

// maxOutput bounds one response, thinking included.
const maxOutput = 8000

const systemPrompt = "You answer questions about the ZENITH source repository. Use the tools to find the answer; " +
	"do not answer from memory. When you know it, reply with the answer in a few sentences and name the file and " +
	"lines that show it. If you cannot find it, say so."

// messenger is the one model call the loop makes.
type messenger interface {
	send(ctx context.Context, p anthropic.MessageNewParams) (*anthropic.Message, error)
}

type sdkModel struct{ client anthropic.Client }

func (m sdkModel) send(ctx context.Context, p anthropic.MessageNewParams) (*anthropic.Message, error) {
	return m.client.Messages.New(ctx, p)
}

type runner struct {
	model    messenger
	name     string
	effort   string
	maxTurns int
	budget   *budget
	env      *env
}

type result struct {
	Question string   `json:"question"`
	Arm      string   `json:"arm"`
	Model    string   `json:"model"`
	Effort   string   `json:"effort"`
	Embedder string   `json:"embedder,omitempty"`
	Answer   string   `json:"answer"`
	Stop     string   `json:"stop"` // end_turn, turn_limit, refusal, max_tokens, error
	Error    string   `json:"error,omitempty"`
	Turns    int      `json:"turns"`
	Calls    []string `json:"tool_calls"`
	Usage    usage    `json:"usage"`
	USD      float64  `json:"usd"`
	Seconds  float64  `json:"seconds"`
}

// ask answers one question with the tools of one arm. It returns an error only
// when the whole run has to stop.
func (r *runner) ask(ctx context.Context, q question, arm string) (res result, err error) {
	res = result{Question: q.ID, Arm: arm, Model: r.name, Effort: r.effort, Calls: []string{}}
	start := time.Now()
	nim, _ := r.model.(*nimModel)
	var waitedBefore time.Duration
	if nim != nil {
		waitedBefore = nim.waited
	}
	defer func() {
		took := time.Since(start)
		if nim != nil { // the free tier's pacing is not the arm's cost
			took -= nim.waited - waitedBefore
		}
		res.Seconds = took.Seconds()
	}()

	params := anthropic.MessageNewParams{
		Model:        anthropic.Model(r.name),
		MaxTokens:    maxOutput,
		System:       []anthropic.TextBlockParam{{Text: systemPrompt}},
		Tools:        toolsFor(arm),
		OutputConfig: anthropic.OutputConfigParam{Effort: anthropic.OutputConfigEffort(r.effort)},
		CacheControl: anthropic.NewCacheControlEphemeralParam(),
		Messages:     []anthropic.MessageParam{anthropic.NewUserMessage(anthropic.NewTextBlock(q.Question))},
	}
	for res.Turns < r.maxTurns {
		body, err := json.Marshal(params)
		if err != nil {
			return res, err
		}
		worst := r.budget.worst(len(body), maxOutput)
		worstUse := usage{Input: int64(len(body)) / 2, Output: maxOutput}
		if err := r.budget.allows(worst, worstUse.Input+worstUse.Output); err != nil {
			return res, err
		}
		msg, err := r.model.send(ctx, params)
		if err != nil {
			// A request the API refused outright costs nothing. Otherwise it
			// may have been answered and billed, so count the most it could be.
			var api *anthropic.Error
			var nim *refused
			if errors.As(err, &nim) {
				return res, err
			}
			if !errors.As(err, &api) {
				if lerr := r.budget.add(worst, worstUse, q.ID+"/"+arm+": no response, worst case assumed"); lerr != nil {
					return res, lerr
				}
				res.USD += worst
			} else if api.StatusCode == 401 || api.StatusCode == 403 || api.StatusCode == 404 {
				return res, err
			}
			res.Stop, res.Error = "error", err.Error()
			return res, nil
		}
		res.Turns++
		u := usage{
			Input: msg.Usage.InputTokens, CacheWrite: msg.Usage.CacheCreationInputTokens,
			CacheRead: msg.Usage.CacheReadInputTokens, Output: msg.Usage.OutputTokens,
		}
		usd := r.budget.prices.cost(u)
		if err := r.budget.add(usd, u, q.ID+"/"+arm); err != nil {
			return res, err
		}
		res.Usage.Input += u.Input
		res.Usage.CacheWrite += u.CacheWrite
		res.Usage.CacheRead += u.CacheRead
		res.Usage.Output += u.Output
		res.USD += usd

		var text []string
		var results []anthropic.ContentBlockParamUnion
		for _, block := range msg.Content {
			switch b := block.AsAny().(type) {
			case anthropic.TextBlock:
				text = append(text, b.Text)
			case anthropic.ToolUseBlock:
				if msg.StopReason != anthropic.StopReasonToolUse {
					continue // a call cut off by max_tokens is not run
				}
				res.Calls = append(res.Calls, b.Name+" "+string(b.Input))
				out, err := r.env.call(ctx, arm, b.Name, b.Input)
				if err != nil {
					out = err.Error()
				}
				results = append(results, anthropic.NewToolResultBlock(b.ID, out, err != nil))
			}
		}
		if msg.StopReason != anthropic.StopReasonToolUse || len(results) == 0 {
			res.Answer, res.Stop = strings.Join(text, "\n"), string(msg.StopReason)
			return res, nil
		}
		// The response goes back unchanged, thinking blocks included.
		params.Messages = append(params.Messages, msg.ToParam(), anthropic.NewUserMessage(results...))
	}
	res.Stop = "turn_limit"
	return res, nil
}

// runAll asks every question in every arm, skipping those already answered.
func runAll(ctx context.Context, r *runner, questions []question, arms []string, embedder, file string, log io.Writer) error {
	done, err := readResults(file)
	if err != nil {
		return err
	}
	have := map[string]bool{}
	for _, d := range done {
		if d.Stop != "error" {
			have[d.Question+"/"+d.Arm] = true
		}
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	for i, q := range questions {
		for j := range arms {
			arm := arms[(i+j)%len(arms)] // no arm always goes first
			if have[q.ID+"/"+arm] {
				continue
			}
			res, err := r.ask(ctx, q, arm)
			if err != nil {
				return err
			}
			if arm == armZenith {
				res.Embedder = embedder
			}
			line, err := json.Marshal(res)
			if err != nil {
				return err
			}
			if _, err := f.Write(append(line, '\n')); err != nil {
				return err
			}
			fmt.Fprintf(log, "%s %-8s %-10s turns %2d  $%.3f  %.0fs  (spent $%.2f)\n",
				q.ID, arm, res.Stop, res.Turns, res.USD, res.Seconds, r.budget.spent)
		}
	}
	return nil
}
