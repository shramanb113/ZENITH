package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// readResults returns the last result of each question and arm, in file order.
func readResults(file string) ([]result, error) {
	f, err := os.Open(file)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []result
	at := map[string]int{}
	s := bufio.NewScanner(f)
	s.Buffer(nil, 1<<24)
	for s.Scan() {
		var r result
		if err := json.Unmarshal(s.Bytes(), &r); err != nil {
			return nil, fmt.Errorf("%s: %w", file, err)
		}
		k := r.Question + "/" + r.Arm
		if i, ok := at[k]; ok {
			out[i] = r
			continue
		}
		at[k] = len(out)
		out = append(out, r)
	}
	return out, s.Err()
}

// blind names a result without telling the judge which arm gave it.
func blind(r result) string {
	h := sha256.Sum256([]byte(r.Question + "\x00" + r.Arm + "\x00" + r.Answer))
	return fmt.Sprintf("%x", h[:4])
}

// writeReport writes judge.md (answers without their arm) and verdicts.csv, and
// prints totals per arm, with correctness once verdicts have been filled in.
func writeReport(dir string, set questionSet, w io.Writer) error {
	results, err := readResults(filepath.Join(dir, "results.jsonl"))
	if err != nil {
		return err
	}
	if len(results) == 0 {
		return errors.New("no results in " + dir)
	}
	verdictFile := filepath.Join(dir, "verdicts.csv")
	verdicts := map[string]string{}
	if f, err := os.Open(verdictFile); err == nil {
		rows, err := csv.NewReader(f).ReadAll()
		f.Close()
		if err != nil {
			return fmt.Errorf("%s: %w", verdictFile, err)
		}
		for _, row := range rows {
			if len(row) >= 3 {
				verdicts[row[1]] = strings.ToLower(strings.TrimSpace(row[2]))
			}
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}

	var sheet strings.Builder
	sheet.WriteString("# Judging sheet\n\nIn verdicts.csv put y (right) or n (wrong or incomplete) beside each key.\n")
	rows := [][]string{{"question", "key", "correct"}}
	for _, q := range set.Questions {
		var mine []result
		for _, r := range results {
			if r.Question == q.ID {
				mine = append(mine, r)
			}
		}
		if len(mine) == 0 {
			continue
		}
		slices.SortFunc(mine, func(a, b result) int { return strings.Compare(blind(a), blind(b)) })
		fmt.Fprintf(&sheet, "\n## %s: %s\n\nExpected: %s\n\nEvidence:", q.ID, q.Question, q.Answer)
		for _, e := range q.Evidence {
			fmt.Fprintf(&sheet, " %s:%d-%d", e.File, e.Start, e.End)
		}
		sheet.WriteString("\n")
		for _, r := range mine {
			answer := r.Answer
			if r.Stop != "end_turn" {
				answer = "(stopped: " + r.Stop + ") " + answer
			}
			fmt.Fprintf(&sheet, "\n### %s\n\n%s\n", blind(r), answer)
			v := verdicts[blind(r)]
			rows = append(rows, []string{q.ID, blind(r), v})
		}
	}
	if err := os.WriteFile(filepath.Join(dir, "judge.md"), []byte(sheet.String()), 0o644); err != nil {
		return err
	}
	f, err := os.Create(verdictFile)
	if err != nil {
		return err
	}
	if err := errors.Join(csv.NewWriter(f).WriteAll(rows), f.Close()); err != nil {
		return err
	}

	fmt.Fprintf(w, "%-8s %4s %9s %9s %11s %10s %8s %8s\n", "arm", "runs", "correct", "judged", "input tok", "output", "USD", "seconds")
	for _, arm := range armNames {
		var n, right, judged int
		var u usage
		var usd, secs float64
		for _, r := range results {
			if r.Arm != arm {
				continue
			}
			n++
			switch verdicts[blind(r)] {
			case "y":
				right, judged = right+1, judged+1
			case "n":
				judged++
			}
			u.Input += r.Usage.Input + r.Usage.CacheRead + r.Usage.CacheWrite
			u.Output += r.Usage.Output
			usd += r.USD
			secs += r.Seconds
		}
		if n == 0 {
			continue
		}
		fmt.Fprintf(w, "%-8s %4d %9d %9d %11d %10d %8.2f %8.0f\n", arm, n, right, judged, u.Input, u.Output, usd, secs)
	}
	fmt.Fprintf(w, "\nInput tokens include cached ones. Judge %s, then run -report again.\n", filepath.Join(dir, "judge.md"))
	return nil
}
