package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/weborpanel/webor/internal/ipc"
)

type approvalInfo struct {
	ID         string `json:"id"`
	Operation  string `json:"operation"`
	ArgsJSON   string `json:"args_json"`
	Status     string `json:"status,omitempty"`
	ApprovedBy string `json:"approved_by,omitempty"`
	CreatedAt  string `json:"created_at,omitempty"`
	ExpiresAt  string `json:"expires_at"`
}

func (a approvalInfo) args() map[string]any {
	var m map[string]any
	_ = json.Unmarshal([]byte(a.ArgsJSON), &m)
	return m
}

var approvalTitles = map[string]string{
	"ApplyManifest":           "Apply webor.yaml changes",
	ipc.OpDeleteSiteUser:      "Delete site and its data",
	ipc.OpEnsureSiteDatabase:  "Create database",
	ipc.OpDropSiteDatabase:    "Remove database",
	ipc.OpApplyUpdate:         "Update Webor",
	ipc.OpBackupConfigure:     "Change backup storage",
	ipc.OpBackupForget:        "Prune old backup snapshots",
	ipc.OpBackupRestore:       "Restore from S3 backup",
	ipc.OpBackupImportRestore: "Restore from uploaded backup file",
	ipc.OpInstallPostgres:     "Install PostgreSQL",
	ipc.OpInstallMariaDB:      "Install MariaDB",
	ipc.OpInstallValkey:       "Install Valkey",
}

func approvalTitle(op string) string {
	if t, ok := approvalTitles[op]; ok {
		return t
	}
	return op
}

func argString(args map[string]any, key string) string {
	s, _ := args[key].(string)
	return s
}

func argStrings(args map[string]any, key string) []string {
	raw, _ := args[key].([]any)
	var out []string
	for _, v := range raw {
		if s, ok := v.(string); ok && s != "" {
			out = append(out, s)
		}
	}
	return out
}

// approvalSubject is the short "what it touches" shown next to the title.
func approvalSubject(args map[string]any) string {
	for _, k := range []string{"site", "domain"} {
		if s := argString(args, k); s != "" {
			return s
		}
	}
	if sites := argStrings(args, "sites"); len(sites) > 0 {
		return strings.Join(sites, ", ")
	}
	if b, _ := args["include_panel"].(bool); b {
		return "panel settings"
	}
	for _, k := range []string{"version", "bucket"} {
		if s := argString(args, k); s != "" {
			return s
		}
	}
	return ""
}

func approvalPlan(op string, args map[string]any) []string {
	if lines := argStrings(args, "lines"); len(lines) > 0 {
		return lines
	}
	domain := argString(args, "domain")
	switch op {
	case ipc.OpDeleteSiteUser:
		return []string{fmt.Sprintf("Delete site %s with its system user, files, and databases", domain)}
	case ipc.OpEnsureSiteDatabase:
		return []string{fmt.Sprintf("Create %s database %q for %s", argString(args, "engine"), argString(args, "id"), domain)}
	case ipc.OpDropSiteDatabase:
		return []string{fmt.Sprintf("Drop %s database %q of %s (its data is deleted)", argString(args, "engine"), argString(args, "id"), domain)}
	case ipc.OpApplyUpdate:
		return []string{
			fmt.Sprintf("Update Webor to %s from the %s channel", argString(args, "version"), argString(args, "channel")),
			"Download from " + argString(args, "base_url"),
		}
	case ipc.OpBackupConfigure:
		lines := []string{
			"Store backups in bucket " + argString(args, "bucket"),
			"Endpoint " + argString(args, "endpoint"),
		}
		if r := argString(args, "region"); r != "" {
			lines = append(lines, "Region "+r)
		}
		if p := argString(args, "prefix"); p != "" {
			lines = append(lines, "Prefix "+p)
		}
		return lines
	case ipc.OpBackupForget:
		return []string{"Delete backup snapshots that the retention policy no longer keeps"}
	case ipc.OpBackupRestore:
		return append([]string{"Restore S3 snapshot " + argString(args, "snapshot_id")}, restorePlan(args)...)
	case ipc.OpBackupImportRestore:
		return append([]string{"Restore uploaded backup file " + argString(args, "token")}, restorePlan(args)...)
	case ipc.OpInstallPostgres, ipc.OpInstallMariaDB, ipc.OpInstallValkey:
		return []string{strings.TrimPrefix(approvalTitle(op), "Install ") + ": install from system packages and start the service"}
	}
	keys := make([]string, 0, len(args))
	for k := range args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	lines := make([]string, 0, len(keys))
	for _, k := range keys {
		v, _ := json.Marshal(args[k])
		lines = append(lines, k+": "+string(v))
	}
	return lines
}

func restorePlan(args map[string]any) []string {
	var lines []string
	for _, site := range argStrings(args, "sites") {
		lines = append(lines, "Replace files and databases of "+site)
	}
	if b, _ := args["include_panel"].(bool); b {
		lines = append(lines, "Replace panel settings, accounts, and site config")
	}
	return lines
}

func relTime(iso string, now time.Time) string {
	t, err := time.Parse(time.RFC3339, iso)
	if err != nil {
		return iso
	}
	d := t.Sub(now)
	if d < 0 {
		return roundDur(-d) + " ago"
	}
	return "in " + roundDur(d)
}

func roundDur(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d.Seconds()))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func approvalHeadline(a approvalInfo) string {
	line := approvalTitle(a.Operation)
	if s := approvalSubject(a.args()); s != "" {
		line += " — " + s
	}
	return termSafe(line)
}

func approvalTimes(a approvalInfo, now time.Time) string {
	var parts []string
	if a.CreatedAt != "" {
		parts = append(parts, "created "+relTime(a.CreatedAt, now))
	}
	parts = append(parts, "expires "+relTime(a.ExpiresAt, now))
	return strings.Join(parts, ", ")
}

func printApprovalDetails(a approvalInfo, now time.Time) {
	args := a.args()
	fmt.Println(approvalHeadline(a))
	for _, line := range approvalPlan(a.Operation, args) {
		fmt.Println("  -", termSafe(line))
	}
	if h := argString(args, "plan_hash"); h != "" {
		if len(h) > 12 {
			h = h[:12]
		}
		fmt.Println("  plan", termSafe(h))
	}
	fmt.Printf("  id %s, %s\n", termSafe(a.ID), approvalTimes(a, now))
}

func helperCall(socket, op string, args any) (string, error) {
	raw, _ := json.Marshal(args)
	resp, err := ipc.Call(socket, ipc.Request{ID: "wbr", Operation: op, Args: raw})
	if err != nil {
		return "", err
	}
	if !resp.OK {
		return "", errors.New(resp.Error)
	}
	return resp.Message, nil
}

func listApprovals(socket string) ([]approvalInfo, error) {
	msg, err := helperCall(socket, ipc.OpListApprovals, struct{}{})
	if err != nil {
		return nil, err
	}
	var rows []approvalInfo
	if err := json.Unmarshal([]byte(msg), &rows); err != nil {
		return nil, fmt.Errorf("unexpected helper reply: %w", err)
	}
	return rows, nil
}

func getApproval(socket, id string) (approvalInfo, error) {
	msg, err := helperCall(socket, ipc.OpGetApproval, ipc.GetApprovalArgs{ID: id})
	if err != nil {
		return approvalInfo{}, err
	}
	var a approvalInfo
	if err := json.Unmarshal([]byte(msg), &a); err != nil {
		return approvalInfo{}, fmt.Errorf("unexpected helper reply: %w", err)
	}
	return a, nil
}

func waitingApprovals(rows []approvalInfo) []approvalInfo {
	var out []approvalInfo
	for _, a := range rows {
		if a.ApprovedBy == "" {
			out = append(out, a)
		}
	}
	return out
}

func approveList(socket string, asJSON bool) int {
	rows, err := listApprovals(socket)
	if err != nil {
		fmt.Fprintln(os.Stderr, termSafe(err.Error()))
		return 1
	}
	if asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rows)
		return 0
	}
	if len(rows) == 0 {
		fmt.Println("No pending approvals.")
		return 0
	}
	now := time.Now()
	for i, a := range rows {
		if i > 0 {
			fmt.Println()
		}
		printApprovalDetails(a, now)
		if a.ApprovedBy != "" {
			fmt.Println("  approved, waiting for the panel to run it")
		}
	}
	return 0
}

func approveOne(socket, id string) int {
	a, err := getApproval(socket, id)
	if err != nil {
		fmt.Fprintln(os.Stderr, termSafe(err.Error()))
		return 1
	}
	if a.Status != "pending" {
		fmt.Fprintf(os.Stderr, "approval %s is %s; nothing to approve\n", termSafe(id), termSafe(a.Status))
		return 1
	}
	fmt.Println("Approving request:")
	printApprovalDetails(a, time.Now())
	fmt.Println()
	if !stdinIsTTY() {
		fmt.Fprintln(os.Stderr, "refusing to approve without a terminal confirmation")
		return 1
	}
	if !confirmTTY("Approve?") {
		fmt.Println("Not approved.")
		return 1
	}
	if _, err := helperCall(socket, ipc.OpApprove, ipc.ApproveArgs{ID: a.ID, ApprovedBy: "wbr"}); err != nil {
		fmt.Fprintln(os.Stderr, termSafe(err.Error()))
		return 1
	}
	fmt.Println("Approved. The panel will continue the action.")
	return 0
}

func denyOne(socket, id string) int {
	if _, err := helperCall(socket, ipc.OpDenyApproval, ipc.ApproveArgs{ID: id, ApprovedBy: "wbr"}); err != nil {
		fmt.Fprintln(os.Stderr, termSafe(err.Error()))
		return 1
	}
	fmt.Println("Denied", termSafe(id))
	return 0
}

// approvePicker lists waiting approvals and lets root review them one at a
// time. Every approval still shows its full plan and needs its own "y".
func approvePicker(socket string) int {
	if !stdinIsTTY() {
		code := approveList(socket, false)
		fmt.Fprintln(os.Stderr, "Run in a terminal to choose interactively, or: sudo wbr approve <id>")
		return code
	}
	for {
		rows, err := listApprovals(socket)
		if err != nil {
			fmt.Fprintln(os.Stderr, termSafe(err.Error()))
			return 1
		}
		pending := waitingApprovals(rows)
		if len(pending) == 0 {
			fmt.Println("No pending approvals.")
			return 0
		}
		now := time.Now()
		fmt.Println("Pending approvals:")
		for i, a := range pending {
			fmt.Printf("  %d) %s\n", i+1, approvalHeadline(a))
			fmt.Printf("     %s\n", approvalTimes(a, now))
		}
		fmt.Println()
		for {
			fmt.Fprintf(os.Stderr, "Choose 1-%d to review, d<number> to deny, r to refresh, q to quit: ", len(pending))
			line, ok := readLine()
			if !ok {
				fmt.Println()
				return 0
			}
			line = strings.ToLower(line)
			if line == "q" {
				return 0
			}
			if line == "r" {
				break
			}
			deny := strings.HasPrefix(line, "d")
			n, err := strconv.Atoi(strings.TrimSpace(strings.TrimPrefix(line, "d")))
			if err != nil || n < 1 || n > len(pending) {
				continue
			}
			a := pending[n-1]
			fmt.Println()
			if deny {
				fmt.Println("Denying request:")
				printApprovalDetails(a, time.Now())
				if confirmTTY("Deny?") {
					denyOne(socket, a.ID)
				}
			} else {
				approveOne(socket, a.ID)
			}
			fmt.Println()
			break
		}
	}
}
