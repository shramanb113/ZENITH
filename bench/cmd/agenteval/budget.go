package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"os"
)

type prices struct{ In, Out, CacheRead, CacheWrite float64 } // dollars per million tokens

type usage struct {
	Input      int64 `json:"input_tokens"`
	CacheWrite int64 `json:"cache_write_tokens"`
	CacheRead  int64 `json:"cache_read_tokens"`
	Output     int64 `json:"output_tokens"`
}

func (p prices) cost(u usage) float64 {
	return (float64(u.Input)*p.In + float64(u.CacheWrite)*p.CacheWrite +
		float64(u.CacheRead)*p.CacheRead + float64(u.Output)*p.Out) / 1e6
}

var errBudget = errors.New("spending limit reached")

// budget refuses a request whose worst case would pass the limit, and writes
// every charge to a ledger so that later runs count it too.
type budget struct {
	limit, spent float64
	prices       prices
	ledger       *os.File

	// Caps for an API that is not billed in dollars; used when maxRequests > 0.
	maxRequests, maxTokens int64
	requests, tokens       int64
}

type charge struct {
	USD   float64 `json:"usd"`
	Note  string  `json:"note"`
	Usage usage   `json:"usage"`
}

func openBudget(file string, limit float64, p prices) (*budget, error) {
	b := &budget{limit: limit, prices: p}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_RDWR|os.O_APPEND, 0o644)
	if err != nil {
		return nil, err
	}
	s := bufio.NewScanner(f)
	for s.Scan() {
		var c charge
		if err := json.Unmarshal(s.Bytes(), &c); err != nil {
			f.Close()
			return nil, fmt.Errorf("%s is damaged, so what was spent is unknown: %w", file, err)
		}
		b.spent += c.USD
		b.count(c.Usage)
	}
	if err := s.Err(); err != nil {
		f.Close()
		return nil, err
	}
	b.ledger = f
	return b, nil
}

// worst is the most a request of this size can cost. A token is never shorter
// than a byte, but text averages well over two, so half the bytes is generous.
func (b *budget) worst(requestBytes int, maxOutput int64) float64 {
	in := float64(requestBytes) / 2
	return (in*max(b.prices.In, b.prices.CacheWrite) + float64(maxOutput)*b.prices.Out) / 1e6
}

func (b *budget) count(u usage) {
	b.requests++
	b.tokens += u.Input + u.CacheWrite + u.CacheRead + u.Output
}

// allows says whether one more request fits, given the most it can cost and use.
func (b *budget) allows(worst float64, worstTokens int64) error {
	if b.maxRequests > 0 {
		if b.requests+1 > b.maxRequests || b.tokens+worstTokens > b.maxTokens {
			return fmt.Errorf("%w: %d of %d requests and %d of %d tokens used, and the next request could use %d tokens",
				errBudget, b.requests, b.maxRequests, b.tokens, b.maxTokens, worstTokens)
		}
		return nil
	}
	if b.spent+worst > b.limit {
		return fmt.Errorf("%w: spent $%.4f of $%.2f, and the next request could cost $%.4f", errBudget, b.spent, b.limit, worst)
	}
	return nil
}

func (b *budget) add(usd float64, u usage, note string) error {
	b.spent += usd
	b.count(u)
	line, err := json.Marshal(charge{USD: usd, Note: note, Usage: u})
	if err != nil {
		return err
	}
	_, err = b.ledger.Write(append(line, '\n'))
	return err
}

func (b *budget) close() { _ = b.ledger.Close() }
