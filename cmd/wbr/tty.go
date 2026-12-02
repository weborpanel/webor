package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
)

func printApprovalPlan(preview map[string]any) {
	args, _ := preview["args_json"].(string)
	var doc struct {
		Lines    []string `json:"lines"`
		PlanHash string   `json:"plan_hash"`
	}
	if json.Unmarshal([]byte(args), &doc) == nil && len(doc.Lines) > 0 {
		for _, line := range doc.Lines {
			fmt.Println("-", line)
		}
		if doc.PlanHash != "" {
			short := doc.PlanHash
			if len(short) > 12 {
				short = short[:12]
			}
			fmt.Println("plan", short)
		}
		return
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	_ = enc.Encode(preview)
}

func confirmTTY() bool {
	info, err := os.Stdin.Stat()
	if err != nil || info.Mode()&os.ModeCharDevice == 0 {
		return false
	}
	fmt.Fprint(os.Stderr, "Approve? [y/N] ")
	line, err := bufio.NewReader(os.Stdin).ReadString('\n')
	if err != nil && err != io.EOF {
		return false
	}
	line = strings.TrimSpace(strings.ToLower(line))
	return line == "y" || line == "yes"
}
