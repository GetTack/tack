package tui

import (
	"io"
	"os"
	"strings"
	"time"
)

// maxLogBytes borne ce qui est lu d'un log : un build peut en écrire bien plus.
const maxLogBytes = 1 << 20

// logLine est une ligne du log d'un déploiement (voir logx.Logger).
type logLine struct {
	at     time.Time
	step   string
	stream string
	text   string
}

func (l logLine) fromTack() bool { return l.stream == "tack" }

// readLog lit la fin du log path. truncated indique que son début manque.
func readLog(path string) (lines []logLine, truncated bool, err error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	text, truncated, err := readTail(f, maxLogBytes)
	if err != nil {
		return nil, false, err
	}
	for _, line := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		if line != "" {
			lines = append(lines, parseLogLine(line))
		}
	}
	return lines, truncated, nil
}

// readTail lit au plus limit octets à la fin de f, à partir d'un début de ligne.
func readTail(f *os.File, limit int64) (text string, truncated bool, err error) {
	info, err := f.Stat()
	if err != nil {
		return "", false, err
	}
	start := max(0, info.Size()-limit)
	data, err := io.ReadAll(io.NewSectionReader(f, start, limit))
	if err != nil {
		return "", false, err
	}
	text = string(data)
	if start > 0 {
		_, text, _ = strings.Cut(text, "\n")
	}
	return text, start > 0, nil
}

// parseLogLine lit « date [étape] flux | texte ». Une ligne d'une autre forme
// est gardée telle quelle.
func parseLogLine(line string) logLine {
	head, text, ok := strings.Cut(line, " | ")
	date, rest, found := strings.Cut(head, " [")
	end := strings.LastIndex(rest, "] ")
	at, err := time.Parse("2006-01-02T15:04:05.000Z", date)
	if !ok || !found || end < 0 || err != nil {
		return logLine{text: line}
	}
	step := rest[:end]
	if step == "-" {
		step = "tack"
	}
	return logLine{at: at, step: step, stream: rest[end+2:], text: text}
}
