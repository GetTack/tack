package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/gettack/tack/internal/docker"
	"github.com/gettack/tack/internal/inventory"
	"github.com/gettack/tack/internal/state"
	"github.com/gettack/tack/internal/testutil"
)

const releaseConfig = `version: 1
name: shop
release:
  ports: [3001, 3002]
  door:
    listen: 127.0.0.1:3000
  start: ./start
  stop: ./stop
  check:
    tcp: {}
steps:
  - name: build
    run: make
  - uses: release
`

// fixture est une interface ouverte sur un projet « shop » déployé trois fois,
// avec un commit d'avance.
type fixture struct {
	*model
	t     *testing.T
	root  string
	calls string
}

// open prépare le projet. script est le corps du faux binaire tack.
func open(t *testing.T, script string) *fixture {
	t.Helper()
	root := t.TempDir()
	dir := testutil.GitRepo(t, map[string]string{"tack.yml": releaseConfig})
	live := testutil.Git(t, dir, "rev-parse", "HEAD")
	testutil.Commit(t, dir, map[string]string{"a": "1"}, "Ajoute le panier")
	f := &fixture{t: t, root: root, calls: filepath.Join(t.TempDir(), "calls")}
	started := time.Now().Add(-48 * time.Hour)
	for i, r := range []state.Record{
		{ID: "20260101-000000-aaaaaaa", Status: state.StatusSucceeded, SHA: strings.Repeat("a", 40), Tag: "aaaaaaa", Slot: "b"},
		{ID: "20260102-000000-bbbbbbb", Status: state.StatusFailed, SHA: strings.Repeat("b", 40), Tag: "bbbbbbb", FailedStep: "build", Error: "build : code 2", Slot: "a", PreviousSlot: "b"},
		{ID: "20260103-000000-ccccccc", Status: state.StatusSucceeded, SHA: live, Tag: live[:7], Slot: "a", PreviousSlot: "b"},
	} {
		start := started.Add(time.Duration(i) * time.Hour)
		end := start.Add(90 * time.Second)
		r.Project, r.Kind, r.Origin, r.TriggeredBy = "shop", state.KindDeploy, state.OriginUser, state.CurrentAccount()
		r.ConfigPath, r.StartedAt, r.FinishedAt = filepath.Join(dir, "tack.yml"), start, &end
		r.Steps = []state.StepResult{{Name: "build", Status: state.StepOK, StartedAt: &start, FinishedAt: &end}}
		f.save(&r)
	}
	exe := filepath.Join(t.TempDir(), "tack")
	testutil.WriteFile(t, exe, "#!/bin/sh\necho \"$@\" >> "+f.calls+"\n"+script+"\n")
	if err := os.Chmod(exe, 0o755); err != nil {
		t.Fatal(err)
	}
	f.model = newModel(Options{Root: root, Executable: exe, Version: "0.1.0", Identity: "deploy@srv"})
	f.w, f.h = 100, 30
	f.reload()
	return f
}

func (f *fixture) save(r *state.Record) {
	f.t.Helper()
	store := state.New(f.root, "shop")
	if err := store.Init(); err != nil {
		f.t.Fatal(err)
	}
	if err := store.Save(r); err != nil {
		f.t.Fatal(err)
	}
}

// reload relit tout, comme le fait l'interface au fil du temps.
func (f *fixture) reload() {
	f.t.Helper()
	f.Update(f.loadInventory("")())
	if p := f.current(); p != nil {
		// Aucune porte ne tourne dans ces tests : on la suppose joignable.
		p.DoorErr = nil
		f.Update(f.loadHistory(p.Name)())
	}
}

var keyCodes = map[string]rune{"enter": tea.KeyEnter, "esc": tea.KeyEscape, "down": tea.KeyDown, "up": tea.KeyUp, "right": tea.KeyRight, "left": tea.KeyLeft}

func (f *fixture) press(keys ...string) {
	for _, k := range keys {
		msg := tea.KeyPressMsg{Text: k, Code: []rune(k)[0]}
		if code, ok := keyCodes[k]; ok {
			msg = tea.KeyPressMsg{Code: code}
		}
		if k == "ctrl+c" {
			msg = tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl}
		}
		f.Update(msg)
	}
}

func text(c *canvas) string {
	var b strings.Builder
	for _, row := range c.cells {
		for _, cell := range row {
			b.WriteString(cell.text)
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func (f *fixture) expect(wants ...string) {
	f.t.Helper()
	got := text(f.draw())
	for _, want := range wants {
		if !strings.Contains(got, want) {
			f.t.Errorf("« %s » absent de l'écran :\n%s", want, got)
		}
	}
}

// finish attend la fin de la commande lancée.
func (f *fixture) finish() {
	f.t.Helper()
	r := f.runs["shop"]
	if r == nil {
		f.t.Fatal("aucune commande lancée")
	}
	f.Update(r.wait())
}

func (f *fixture) called() string {
	f.t.Helper()
	data, err := os.ReadFile(f.calls)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		f.t.Fatal(err)
	}
	return string(data)
}

func TestScreensShowTheProject(t *testing.T) {
	f := open(t, "")
	live := f.current().LiveTag
	f.expect("Projets", "shop", "1 commit à déployer", "v0.1.0", "deploy@srv", "porte :3000", "Ajoute le panier")
	f.press("enter")
	f.expect("tack › shop", "a  "+live, "b  libre", "échec à build", "@"+state.CurrentAccount())
	f.press("s")
	f.expect("3 déploiements", "■ 2 réussis", "□ 1 échec", "build", "code 2")
	f.press("esc", "r")
	f.expect("aaaaaaa démarre à côté, emplacement b, port 3002", "la base de données ne revient pas")
	f.press("esc", "d")
	f.expect(live+"  ──▶  ", "démarre à côté, port 3002", "retour à "+live, "arrête "+live, "Durée habituelle : 1m30s")
}

func TestEveryScreenFitsEverySize(t *testing.T) {
	f := open(t, "")
	f.latest = "0.2.0"
	for _, size := range [][2]int{{80, 24}, {100, 30}, {220, 60}, {81, 200}, {40, 10}, {1, 1}, {0, 0}} {
		for s := screenHome; s <= screenStats; s++ {
			for view := range viewNames {
				f.screen, f.view = s, view
				f.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				lines := strings.Split(f.draw().render(darkPalette), "\n")
				if size[1] > 0 && len(lines) != size[1] {
					t.Errorf("écran %d en %v : %d lignes", s, size, len(lines))
				}
				for y, line := range lines {
					if width(line) != size[0] {
						t.Fatalf("écran %d en %v, ligne %d : largeur %d", s, size, y, width(line))
					}
				}
			}
		}
	}
}

func TestDeployNeedsAConfirmation(t *testing.T) {
	f := open(t, "")
	f.press("d")
	if f.screen != screenPlan || len(f.runs) != 0 {
		t.Fatal("d doit montrer le plan sans rien lancer")
	}
	f.press("esc")
	if len(f.runs) != 0 {
		t.Fatal("Échap ne doit rien lancer")
	}
	f.press("d", "g", "enter")
	f.finish()
	if want := "deploy -f " + f.current().ConfigPath + " --pull\n"; f.called() != want {
		t.Errorf("commande lancée : %q, attendu %q", f.called(), want)
	}
}

func TestRollbackTargetIsNeverAnOption(t *testing.T) {
	f := open(t, "")
	f.opts.AllowRoot = true
	f.press("r", "enter")
	f.finish()
	if want := "rollback --allow-root --yes -f " + f.current().ConfigPath + " -- 20260101-000000-aaaaaaa\n"; f.called() != want {
		t.Errorf("commande lancée : %q, attendu %q", f.called(), want)
	}
}

func TestRefusedDeployShowsWhy(t *testing.T) {
	f := open(t, "echo '✗ verrou détenu par alice'; exit 5")
	f.press("d", "enter")
	f.finish()
	f.reload()
	f.expect("tack n'a pas démarré le déploiement", "verrou détenu par alice")
	f.press("enter")
	if f.screen != screenProject {
		t.Errorf("écran %d après la fin", f.screen)
	}
}

// startDeploy lance un déploiement qui dure, et en écrit l'enregistrement
// comme le ferait tack.
func startDeploy(t *testing.T) *fixture {
	t.Helper()
	f := open(t, "exec sleep 30")
	f.press("d", "enter")
	r := f.runs["shop"]
	t.Cleanup(func() {
		if !r.done {
			_ = r.cmd.Process.Kill()
			_ = r.cmd.Wait()
		}
	})
	now := time.Now()
	f.save(&state.Record{
		ID: "20260104-000000-ddddddd", Project: "shop", Kind: state.KindDeploy, Status: state.StatusRunning, Tag: "ddddddd",
		PreviousTag: f.current().LiveTag, Slot: "b", PreviousSlot: "a", PID: r.pid(), StartedAt: now, ConfigPath: f.current().ConfigPath,
		Steps: []state.StepResult{{Name: "build", Status: state.StepRunning, StartedAt: &now}, {Name: "trial", Status: state.StepPending}},
	})
	f.reload()
	return f
}

func TestLeavingADeployKeepsItRunning(t *testing.T) {
	f := startDeploy(t)
	live := f.current().LiveTag
	f.expect("ddddddd  en cours", "Vos visiteurs voient", live+"  pas encore touchée", "laisser tourner en fond")
	f.press("esc", "esc")
	f.expect("déploiement en cours")
	if f.runs["shop"].done || !f.current().Last.Running() {
		t.Error("le déploiement doit continuer")
	}
	// d ramène au déploiement en cours, sans en lancer un second.
	f.press("d")
	if f.screen != screenDeploy || strings.Count(f.called(), "deploy") > 1 {
		t.Errorf("écran %d, commandes : %q", f.screen, f.called())
	}
}

func TestInterruptingADeployNeedsAConfirmation(t *testing.T) {
	f := startDeploy(t)
	run := f.runs["shop"]
	f.press("ctrl+c")
	f.expect("Interrompre ce déploiement ?")
	f.press("esc")
	if run.interrupted || f.screen != screenDeploy {
		t.Fatal("Échap doit laisser le déploiement continuer")
	}
	f.press("ctrl+c", "enter")
	if !run.interrupted {
		t.Fatal("l'interruption n'a pas été envoyée")
	}
	f.finish()
	if f.canStop() {
		t.Error("une seconde interruption doit être impossible")
	}
}

func TestLogsCannotDriveTheTerminal(t *testing.T) {
	f := open(t, "")
	line := "2026-01-03T00:00:00.000Z [build] out | \x1b]0;titre\x07\x1b[2Jrouge\x1b[31m \u202einversé\rfin"
	testutil.WriteFile(t, state.New(f.root, "shop").LogPath(f.current().Last.ID), line+"\n2026-01-03T00:00:01.000Z [build] tack | OK en 1s\n")
	f.press("l")
	f.Update(f.loadLog("shop", f.wantedLog())())
	f.expect("rouge inverséfin", "OK en 1s")
	if out := f.draw().render(darkPalette); strings.ContainsAny(out, "\x07\r\u202e") || strings.Contains(out, "\x1b[2J") || strings.Contains(out, "titre") {
		t.Errorf("séquence du log transmise au terminal : %q", out)
	}
	f.press("/", "o", "k", "enter")
	if lines := f.shownLines(); len(lines) != 1 || lines[0].text != "OK en 1s" {
		t.Errorf("lignes filtrées : %+v", lines)
	}
}

func TestReadLogKeepsTheEndOfALongLog(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	var b strings.Builder
	for i := range 40000 {
		fmt.Fprintf(&b, "2026-01-03T00:00:00.000Z [-] tack | ligne %d\n", i)
	}
	testutil.WriteFile(t, path, b.String()+"ligne d'une autre forme\n")
	lines, truncated, err := readLog(path)
	if err != nil || !truncated {
		t.Fatalf("truncated = %v, %v", truncated, err)
	}
	last, before := lines[len(lines)-1], lines[len(lines)-2]
	if last.text != "ligne d'une autre forme" || before.step != "tack" || before.text != "ligne 39999" || !strings.HasPrefix(lines[0].text, "ligne ") {
		t.Errorf("lignes : %+v … %+v, %+v", lines[0], before, last)
	}
}

func TestNewVersionIsOffered(t *testing.T) {
	f := open(t, "")
	f.opts.Latest = func(context.Context) (string, error) { return "0.2.0", nil }
	f.Update(f.loadLatest()())
	c := f.draw()
	f.expect("v0.1.0 → v0.2.0", "mettre à jour")
	row := c.cells[c.h-1]
	arrow := slices.IndexFunc(row, func(cell cell) bool { return cell.text == "→" })
	if row[arrow-2].style != bad || row[arrow].style != white || row[arrow+2].style != good {
		t.Errorf("styles : %v %v %v", row[arrow-2].style, row[arrow].style, row[arrow+2].style)
	}
	if _, cmd := f.Update(tea.KeyPressMsg{Text: "u", Code: 'u'}); cmd == nil || !f.wantsUpdate {
		t.Error("u doit fermer l'interface pour mettre à jour")
	}
}

func TestNoNewVersionNothingOffered(t *testing.T) {
	for name, latest := range map[string]func(context.Context) (string, error){
		"à jour":     func(context.Context) (string, error) { return "0.1.0", nil },
		"hors ligne": func(context.Context) (string, error) { return "", errors.New("réseau") },
	} {
		f := open(t, "")
		f.opts.Latest = latest
		f.Update(f.loadLatest()())
		f.press("u")
		if f.latest != "" || f.wantsUpdate {
			t.Errorf("%s : mise à jour proposée", name)
		}
	}
}

func TestMouseSelectsTheProjectUnderIt(t *testing.T) {
	f := open(t, "")
	f.projects = append(f.projects, &inventory.Project{Name: "vitrine"})
	f.Update(tea.MouseMotionMsg{X: 80, Y: listTop + listHeight})
	if f.current().Name != "vitrine" {
		t.Errorf("projet choisi : %s", f.current().Name)
	}
	f.expect("jamais déployé")
	for _, m := range []tea.Mouse{{X: 5, Y: listTop}, {X: 80, Y: 0}, {X: 80, Y: listTop + 2}, {X: 80, Y: 25}} {
		if i := f.pointed(m); i >= 0 {
			t.Errorf("souris en %+v : projet %d", m, i)
		}
	}
}

func TestLongProjectListScrolls(t *testing.T) {
	f := open(t, "")
	for i := range 20 {
		f.projects = append(f.projects, &inventory.Project{Name: fmt.Sprintf("projet-%02d", i)})
	}
	f.expect("de plus ↓")
	f.press("G")
	f.expect("projet-19")
	f.press("g")
	f.expect("● shop")
}

func TestContainersInTroubleAreReported(t *testing.T) {
	f := open(t, "")
	f.current().Containers = &inventory.Containers{Running: 1, Total: 2, List: []docker.Container{
		{Name: "shop-api-1", Service: "api", State: "running"}, {Name: "shop-worker-1", Service: "worker", State: "exited"},
	}}
	f.Update(usageMsg{project: "shop", usages: []docker.Usage{{Name: "shop-api-1", CPU: 2.1, Memory: 184 << 20}}})
	f.expect("1 conteneur en défaut", "en défaut : worker", "2,1 %", "184 Mo", "arrêté")
	f.view = viewUsage
	f.expect("CPU", "Mémoire", "█")
}

func TestInvalidConfigShowsTheReason(t *testing.T) {
	f := open(t, "")
	testutil.WriteFile(t, f.current().ConfigPath, "version: 1\nname: shop\nsteps: []\n")
	f.reload()
	f.expect("à vérifier", "! tack.yml", "moins une étape est requise")
	f.press("d")
	if f.screen != screenHome {
		t.Error("on ne déploie pas avec une configuration invalide")
	}
}

func TestProjectWithoutGit(t *testing.T) {
	f := open(t, "")
	dir := t.TempDir()
	testutil.WriteFile(t, filepath.Join(dir, "tack.yml"), strings.Replace(releaseConfig, "shop", "neuf", 1))
	f.extra = []string{filepath.Join(dir, "tack.yml")}
	f.reload()
	f.press("g", "d")
	f.expect("tack › neuf", "nouvelle version", "sans Git : elle portera la date")
	f.press("g", "enter")
	f.Update(f.runs["neuf"].wait())
	if strings.Contains(f.called(), "--pull") {
		t.Errorf("--pull sans dépôt : %s", f.called())
	}

	store := state.New(f.root, "neuf")
	if err := store.Init(); err != nil {
		t.Fatal(err)
	}
	if err := store.Save(&state.Record{
		ID: "20260105-000000", Tag: "20260105-000000", Project: "neuf", Kind: state.KindDeploy, Status: state.StatusSucceeded,
		Slot: "a", ConfigPath: filepath.Join(dir, "tack.yml"), StartedAt: time.Now(),
	}); err != nil {
		t.Fatal(err)
	}
	f.reload()
	f.show(screenProject)
	f.expect("a  20260105-000000  en ligne, port 3001", "● sans Git", "les changements ne sont pas suivis")
	f.show(screenHome)
	f.expect("20260105-000000  en ligne depuis", "sans Git")
}

func TestUnreadableRepositoryBlocksTheDeploy(t *testing.T) {
	f := open(t, "")
	if err := os.Remove(filepath.Join(f.current().Dir(), ".git", "HEAD")); err != nil {
		t.Fatal(err)
	}
	f.reload()
	f.press("d")
	f.expect("Rien à déployer pour l'instant", "illisible")
	f.press("enter")
	if f.screen != screenPlan || len(f.runs) != 0 {
		t.Error("rien ne doit être lancé")
	}
}

func TestRootDeployCanBeCancelled(t *testing.T) {
	f := open(t, "")
	f.opts.AllowRoot, f.opts.WarnRoot = true, true
	f.press("d", "enter")
	f.Update(tickMsg(time.Now()))
	f.expect("Départ en root dans 5 s")
	f.press("esc")
	f.Update(tickMsg(time.Now().Add(rootDelay)))
	if f.screen != screenProject || len(f.runs) != 0 {
		t.Fatal("un déploiement annulé ne doit pas partir")
	}
	f.press("d", "enter")
	f.Update(tickMsg(time.Now().Add(rootDelay)))
	f.finish()
	if !strings.HasPrefix(f.called(), "deploy --allow-root -f ") {
		t.Errorf("commande lancée : %q", f.called())
	}
}

func TestForgedAuthorIsShown(t *testing.T) {
	r := &state.Record{Origin: state.OriginCI, TriggeredBy: "deploy"}
	c := newCanvas(40, 1)
	putAuthor(c, 0, 0, 40, r)
	if !strings.HasPrefix(text(c), "@deploy (ci)") || c.cells[0][0].style != violet {
		t.Errorf("auteur : %q, style %v", text(c), c.cells[0][0].style)
	}
}

func TestFormatDate(t *testing.T) {
	now := time.Date(2026, 12, 23, 10, 0, 0, 0, time.Local)
	if got := formatDate(time.Date(2026, 8, 1, 9, 5, 0, 0, time.Local), now); got != "1 août 09:05" {
		t.Error(got)
	}
	if got := formatDate(time.Date(2025, 8, 1, 9, 5, 0, 0, time.Local), now); got != "1 août 2025" {
		t.Error(got)
	}
}
