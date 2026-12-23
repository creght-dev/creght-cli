//go:build !windows

package cli

import (
	"bufio"
	"bytes"
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// maxAgentAncestors bounds the walk up the process tree.
const maxAgentAncestors = 12

// listAncestorProcesses returns this process's ancestors, nearest first. Any
// failure (no ps in a container, a timeout) returns what it has so far:
// detection is best effort and must never slow down or fail a command.
func listAncestorProcesses() []procInfo {
	ctx, cancel := context.WithTimeout(context.Background(), 800*time.Millisecond)
	defer cancel()
	// comm is the last column so an executable path with spaces in it (an app
	// bundle, "Application Support") stays whole.
	out, err := exec.CommandContext(ctx, "ps", "-A", "-o", "pid=", "-o", "ppid=", "-o", "comm=").Output()
	if err != nil {
		return nil
	}
	list, pids := ancestorsFromPS(out, os.Getppid())

	// Agents shipped as node/bun/python scripts only show as "node": their
	// first argument names the package. Ask for the arguments of just those.
	var scripted []string
	for i, p := range list {
		if isScriptRuntime(exeBase(p.Exe)) {
			scripted = append(scripted, strconv.Itoa(pids[i]))
		}
	}
	if len(scripted) == 0 {
		return list
	}
	out, err = exec.CommandContext(ctx, "ps", "-o", "pid=", "-o", "args=", "-p", strings.Join(scripted, ",")).Output()
	if err != nil {
		return list
	}
	arg1 := scriptArgsFromPS(out)
	for i := range list {
		list[i].Arg1 = arg1[pids[i]]
	}
	return list
}

// ancestorsFromPS parses `ps -o pid= -o ppid= -o comm=` output and walks up
// from pid, returning the ancestors and their pids.
func ancestorsFromPS(out []byte, pid int) ([]procInfo, []int) {
	type row struct {
		ppid int
		comm string
	}
	rows := map[int]row{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 3 {
			continue
		}
		p, err1 := strconv.Atoi(fields[0])
		pp, err2 := strconv.Atoi(fields[1])
		if err1 != nil || err2 != nil {
			continue
		}
		// Rejoin with the original spacing collapsed: good enough for markers.
		rows[p] = row{ppid: pp, comm: strings.Join(fields[2:], " ")}
	}
	var list []procInfo
	var pids []int
	for i := 0; i < maxAgentAncestors && pid > 1; i++ {
		r, ok := rows[pid]
		if !ok {
			break
		}
		list = append(list, procInfo{Exe: r.comm})
		pids = append(pids, pid)
		pid = r.ppid
	}
	return list, pids
}

// scriptArgsFromPS parses `ps -o pid= -o args=` output into each pid's first
// argument after the executable (the script path).
func scriptArgsFromPS(out []byte) map[int]string {
	res := map[int]string{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for sc.Scan() {
		fields := strings.Fields(sc.Text())
		if len(fields) < 2 {
			continue
		}
		p, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		// fields[1] is the runtime; skip its flags to reach the script.
		for _, f := range fields[2:] {
			if !strings.HasPrefix(f, "-") {
				res[p] = f
				break
			}
		}
	}
	return res
}
