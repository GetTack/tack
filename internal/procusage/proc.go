package procusage

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// ticksPerSecond est l'unité de temps de /proc, fixe sur Linux (USER_HZ).
const ticksPerSecond = 100

// tcpListen est l'état LISTEN dans /proc/net/tcp.
const tcpListen = "0A"

// process est ce que /proc/PID/stat dit d'un processus.
type process struct {
	parent int
	// ticks est le temps CPU consommé ; started distingue deux processus qui
	// ont porté le même numéro.
	ticks, started int64
	// resident est la mémoire en pages, pages partagées comprises.
	resident int64
}

// listeners renvoie les processus qui écoutent sur port, triés.
func listeners(proc string, port int) ([]int, error) {
	sockets, err := listeningSockets(proc, port)
	if err != nil {
		return nil, err
	}
	if len(sockets) == 0 {
		return nil, fmt.Errorf("nothing listens on port %d", port)
	}
	var holders []int
	denied := false
	for _, pid := range pids(proc) {
		// systemd garde aussi les sockets qu'il ouvre pour ses services :
		// toute la machine descend de lui.
		if pid == 1 {
			continue
		}
		dir := filepath.Join(proc, strconv.Itoa(pid), "fd")
		entries, err := os.ReadDir(dir)
		if errors.Is(err, fs.ErrPermission) {
			denied = true
		}
		for _, e := range entries {
			target, err := os.Readlink(filepath.Join(dir, e.Name()))
			if err == nil && sockets[target] {
				holders = append(holders, pid)
				break
			}
		}
	}
	switch {
	case len(holders) > 0:
		return holders, nil
	case denied:
		return nil, fmt.Errorf("port %d is held by another account: use sudo tack", port)
	}
	return nil, fmt.Errorf("no process found behind port %d", port)
}

// listeningSockets renvoie les sockets TCP en écoute sur port, sous la forme
// que prennent les liens de /proc/PID/fd.
func listeningSockets(proc string, port int) (map[string]bool, error) {
	sockets := map[string]bool{}
	suffix := fmt.Sprintf(":%04X", port)
	for _, name := range []string{"tcp", "tcp6"} {
		data, err := os.ReadFile(filepath.Join(proc, "net", name))
		if errors.Is(err, fs.ErrNotExist) {
			continue // IPv6 désactivé
		}
		if err != nil {
			return nil, err
		}
		for line := range strings.Lines(string(data)) {
			// sl local_address rem_address st … uid timeout inode
			f := strings.Fields(line)
			if len(f) > 9 && strings.HasSuffix(f[1], suffix) && f[3] == tcpListen {
				sockets["socket:["+f[9]+"]"] = true
			}
		}
	}
	return sockets, nil
}

// pids liste les processus, du plus petit numéro au plus grand.
func pids(proc string) []int {
	entries, _ := os.ReadDir(proc)
	var found []int
	for _, e := range entries {
		if pid, err := strconv.Atoi(e.Name()); err == nil {
			found = append(found, pid)
		}
	}
	slices.Sort(found)
	return found
}

// family renvoie les processus roots encore présents et leurs descendants.
func family(proc string, roots []int) map[int]process {
	all, children := map[int]process{}, map[int][]int{}
	for _, pid := range pids(proc) {
		if p, ok := readProcess(proc, pid); ok {
			all[pid] = p
			children[p.parent] = append(children[p.parent], pid)
		}
	}
	found := map[int]process{}
	for queue := slices.Clone(roots); len(queue) > 0; queue = queue[1:] {
		pid := queue[0]
		p, exists := all[pid]
		if _, seen := found[pid]; seen || !exists {
			continue
		}
		found[pid] = p
		queue = append(queue, children[pid]...)
	}
	return found
}

// readProcess lit /proc/PID/stat ; false si le processus vient de finir.
func readProcess(proc string, pid int) (process, bool) {
	data, err := os.ReadFile(filepath.Join(proc, strconv.Itoa(pid), "stat"))
	if err != nil {
		return process{}, false
	}
	// Le nom, entre parenthèses, peut contenir des espaces et des parenthèses.
	text := string(data)
	f := strings.Fields(text[strings.LastIndex(text, ")")+1:])
	if len(f) < 22 {
		return process{}, false
	}
	number := func(i int) int64 {
		n, _ := strconv.ParseInt(f[i], 10, 64)
		return n
	}
	return process{parent: int(number(1)), ticks: number(11) + number(12), started: number(19), resident: number(21)}, true
}

// memory renvoie la mémoire du processus. La part proportionnelle (Pss) évite
// de compter plusieurs fois ce que partagent les processus d'une même app.
func memory(proc string, pid int, p process) int64 {
	data, _ := os.ReadFile(filepath.Join(proc, strconv.Itoa(pid), "smaps_rollup"))
	for line := range strings.Lines(string(data)) {
		if f := strings.Fields(line); len(f) == 3 && f[0] == "Pss:" {
			if kib, err := strconv.ParseInt(f[1], 10, 64); err == nil {
				return kib << 10
			}
		}
	}
	return p.resident * int64(os.Getpagesize())
}

// programName renvoie le nom du fichier exécuté : la ligne de commande
// pourrait porter un secret.
func programName(proc string, pid int) string {
	target, err := os.Readlink(filepath.Join(proc, strconv.Itoa(pid), "exe"))
	if err != nil {
		return fmt.Sprintf("process %d", pid)
	}
	// Le noyau ajoute « (deleted) » quand un déploiement a remplacé le fichier.
	return strings.TrimSuffix(filepath.Base(target), " (deleted)")
}
