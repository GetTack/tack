// Terminal de démonstration : simule tack dans la page, sans rien envoyer.
// Les textes suivent internal/engine/console.go, plan.go, cmd/tack/info.go et list.go.
(() => {
  const root = document.querySelector('[data-term]');
  const screen = root.querySelector('[data-screen]');
  const track = window.tackTrack;
  const form = root.querySelector('[data-form]');
  const input = form.querySelector('input');
  const tries = document.querySelector('[data-tries]');
  const calm = matchMedia('(prefers-reduced-motion: reduce)').matches;
  const wait = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

  const two = (n) => String(n).padStart(2, '0');
  const formatTime = (d) => `${two(d.getDate())}/${two(d.getMonth() + 1)}/${d.getFullYear()} ${two(d.getHours())}:${two(d.getMinutes())}:${two(d.getSeconds())}`;
  const idFor = (d, tag) => `${d.toISOString().slice(0, 19).replace(/[-:]/g, '').replace('T', '-')}-${tag}`;
  const randomTag = () => Array.from(crypto.getRandomValues(new Uint8Array(4)), (b) => b.toString(16).padStart(2, '0')).join('').slice(0, 7);

  function record(tag, kind, status, duration, { at = new Date(), reason = '-', live = tag } = {}) {
    return { id: idFor(at, tag), tag, kind, status, duration, at, reason, live };
  }
  const hoursAgo = (h) => new Date(Date.now() - h * 3600e3);
  // Du plus récent au plus ancien ; `live` est la version en production ensuite.
  const history = [
    record('e4f5a6b', 'deploy', 'SUCCEEDED', '1m14s', { at: hoursAgo(26) }),
    record('9c1d07e', 'deploy', 'SUCCEEDED', '1m09s', { at: hoursAgo(75) }),
  ];
  let head = 'a1b2c3d';
  let busy = false;
  let liveSlot = 'a';
  const PORTS = { a: 3001, b: 3002 };

  const liveTag = () => history[0].live;
  const recordOf = (tag) => history.find((r) => r.kind === 'deploy' && r.tag === tag && r.status === 'SUCCEEDED');
  const previous = (tag) => history.find((r) => r.kind === 'deploy' && r.status === 'SUCCEEDED' && r.tag !== tag);

  function print(text, tone = '') {
    const row = document.createElement('div');
    row.className = `row ${tone}`;
    row.textContent = text;
    screen.append(row);
    screen.scrollTop = screen.scrollHeight;
    return row;
  }

  async function step(name, status, ms, indent = '') {
    const row = print(`${indent}▸ ${name} `, 'row--step');
    const dots = document.createElement('i');
    dots.textContent = '.'.repeat(38 - indent.length - name.length);
    row.append(dots, ' ');
    await wait(ms);
    const result = document.createElement('span');
    result.className = status.startsWith('OK') ? 'ok' : 'ko';
    result.textContent = status;
    row.append(result);
  }

  const slot = () => (liveSlot === 'a' ? 'b' : 'a');

  // Bascule, surveillance, puis arrêt de l'ancienne version.
  async function release() {
    track.activate();
    await step('switch', 'OK 0s', 500);
    await step('watch', 'OK 30s', 1900);
    track.confirm();
    await step('stop-old', 'OK 2s', 500);
    liveSlot = slot();
  }

  // bug : '' (aucun), 'trial' (la version ne répond pas) ou 'watch' (elle
  // casse après la bascule).
  async function deploy(bug) {
    const tag = head;
    const before = liveTag();
    const at = new Date();
    print(`kalendoo · ${tag} (main) · srv2`);
    track.prepare(tag);
    await step('build', 'OK 1m01s', 1200);
    await step('migrate', 'OK 3s', 700);
    track.trial(tag);
    if (bug === 'trial') await failTrial(tag, before, at);
    else {
      await step('trial', 'OK 6s', 1500);
      if (bug === 'watch') await failWatch(tag, before, at);
      else {
        await release();
        history.unshift(record(tag, 'deploy', 'SUCCEEDED', '1m42s', { at }));
        print(`✓ SUCCEEDED en 1m42s · log : tack logs ${history[0].id}`, 'ok');
      }
    }
    head = randomTag();
  }

  async function failTrial(tag, before, at) {
    const trial = step('trial', 'FAILED 29s', 2600);
    await wait(900);
    track.failTrial();
    await trial;
    print('  check http : statut 502 (attendu : 200) après 10 tentatives');
    await wait(500);
    track.discard();
    print(`↺ essai retiré (emplacement ${slot()})`);
    history.unshift(record(tag, 'deploy', 'FAILED', '1m33s', { at, reason: 'step_failed', live: before }));
    print(`✗ FAILED en 1m33s (step_failed) · log : tack logs ${history[0].id}`, 'ko');
    print(`# vos visiteurs sont restés sur ${before}`, 'dim');
  }

  async function failWatch(tag, before, at) {
    track.activate();
    await step('switch', 'OK 0s', 500);
    const watch = step('watch', 'FAILED 14s', 2600);
    await wait(1300);
    track.fail();
    await watch;
    print('  check http : statut 502 (attendu : 200) après 3 tentatives');
    print(`# trois échecs de suite au test de tack, et ${before} répond : il revient`, 'dim');
    await wait(600);
    print(`↺ rollback vers ${before}`);
    track.restore();
    await step('switch-back', 'OK 0s', 600, '  ');
    track.discard();
    print(`↺ essai retiré (emplacement ${slot()})`);
    history.unshift(record(tag, 'deploy', 'ROLLED_BACK', '1m27s', { at, reason: 'step_failed', live: before }));
    print("⚠ le rollback n'annule pas les étapes non réversibles déjà exécutées : migrate");
    print(`✗ ROLLED_BACK en 1m27s (step_failed) · log : tack logs ${history[0].id}`, 'ko');
  }

  async function rollback(args) {
    const target = previous(liveTag());
    if (!args.includes('--yes') && !args.includes('-y')) {
      print('# tack demande ici une confirmation. Dans cette démo : tack rollback --yes', 'dim');
      return;
    }
    print(`kalendoo · rollback manuel vers ${target.tag} (${target.id}) · srv2`);
    track.trial(target.tag);
    await step('trial', 'OK 6s', 1200);
    await release();
    history.unshift(record(target.tag, 'rollback', 'SUCCEEDED', '38s'));
    print(`✓ SUCCEEDED en 38s · log : tack logs ${history[0].id}`, 'ok');
  }

  function plan() {
    const live = recordOf(liveTag());
    print(`kalendoo · tack.yml · simulation : rien n'est exécuté
  source     ${head} (main)
  git        sans pull (git.pull: false, sans --pull)
  en prod    ${live.tag} (${live.id})
  essai      emplacement ${slot()} (port ${PORTS[slot()]}), sans visiteurs ; puis bascule
  porte      0.0.0.0:3000 (tcp)
  surveillé  30s après la bascule, retour après 3 échecs de suite si l'ancienne répond
  rollback   vers ${live.tag} (${live.id}) si une étape d'activation échoue
  timeout    30m00s (le rollback a son propre budget, de même durée)

étapes
  1. build ............................ on_fail: abort · timeout 10m00s
       $ docker compose build
  2. migrate .......................... on_fail: abort · timeout 10m00s · non réversible
       $ docker compose run --rm api migrate
  3. trial ............................ on_fail: abort · timeout 10m00s
       $ ./deploy/start.sh
       check http GET http://127.0.0.1:\${TACK_PORT}/health → 200 · 10 × 3s
  4. switch ........................... on_fail: rollback (activation) · timeout 10m00s
  5. watch ............................ on_fail: rollback (activation) · timeout 10m30s
  6. stop-old ......................... on_fail: continue · timeout 10m00s
       $ ./deploy/stop.sh

rollback (TACK_TAG = ${live.tag}, TACK_KIND = rollback ; on_fail ignoré)
  1. switch-back ...................... timeout 10m00s
       check http GET http://127.0.0.1:\${TACK_PORT}/health → 200 · 10 × 3s

notifications
  1. discord : succeeded, failed, rolled_back, rollback_failed, aborted`);
  }

  function status() {
    const live = recordOf(liveTag());
    const last = history[0];
    const reason = last.reason === '-' ? '' : ` (${last.reason})`;
    print(`kalendoo
  en prod    ${live.tag} · deploy ${live.id} du ${formatTime(live.at)}
  actif      emplacement ${liveSlot} (port ${PORTS[liveSlot]})
  porte      ouverte sur 0.0.0.0:3000
  dernier    ${last.id} · ${last.kind} ${last.status}${reason} · ${formatTime(last.at)} · par deployer
  verrou     libre`);
  }

  function table(rows) {
    const widths = rows[0].map((_, col) => Math.max(...rows.map((r) => r[col].length)));
    rows.forEach((r) => print(r.map((cell, col) => cell.padEnd(widths[col])).join('  ').trimEnd(), 'row--wide'));
  }

  function list() {
    table([
      ['PROJET', 'EN PROD', 'DERNIER DÉPLOIEMENT', 'CONTENEURS', 'DOSSIER'],
      ['atelier', '77ab310', `SUCCEEDED ${formatTime(hoursAgo(500))}`, '2/2 en marche', '/srv/atelier'],
      ['kalendoo', liveTag(), `${history[0].status} ${formatTime(history[0].at)}`, '-', '/opt/kalendoo'],
    ]);
  }

  function showHistory() {
    table([
      ['ID', 'TYPE', 'ÉTAT', 'TAG', 'BRANCHE', 'DÉBUT', 'DURÉE', 'PAR', 'CAUSE'],
      ...history.map((r) => [r.id, r.kind, r.status, r.tag, 'main', formatTime(r.at), r.duration, 'deployer', r.reason]),
    ]);
  }

  const help = () => print('Dans cette démo : tack deploy, tack list, tack plan, tack validate, tack status, tack history, tack rollback --yes, clear', 'dim');

  const commands = {
    '': () => print('Pour déployer le projet de ce dossier : tack deploy'),
    deploy: (args, bug) => deploy(bug),
    list,
    plan,
    validate: () => print('✓ tack.yml valide : kalendoo, 6 étape(s), rollback : 1 étape(s), 1 canal(aux) de notification'),
    status,
    history: showHistory,
    rollback,
  };

  async function run(line, bug = '') {
    if (busy) return;
    busy = true;
    tries.querySelectorAll('button').forEach((b) => { b.disabled = true; });
    if (bug) print(bug === 'trial' ? '# le dernier commit contient un bug' : '# le dernier commit casse au bout de quelques secondes', 'dim');
    const prompt = document.createElement('span');
    prompt.className = 'dim';
    prompt.textContent = '/opt/kalendoo $';
    const typed = print(` ${line}`);
    typed.prepend(prompt);
    const [name, ...rest] = line.trim().split(/\s+/);
    const sub = rest[0] && !rest[0].startsWith('-') ? rest[0] : '';
    if (name === 'clear') screen.replaceChildren();
    else if (name === 'tack' && Object.hasOwn(commands, sub)) await commands[sub](rest, bug);
    else if (name) help();
    // Une sortie plus haute que l'écran se lit depuis son début.
    if (screen.scrollHeight - typed.offsetTop > screen.clientHeight) screen.scrollTop = typed.offsetTop;
    busy = false;
    tries.querySelectorAll('button').forEach((b) => { b.disabled = false; });
  }

  form.addEventListener('submit', (event) => {
    event.preventDefault();
    if (busy) return;
    const line = input.value;
    input.value = '';
    run(line);
  });
  tries.addEventListener('click', (event) => {
    const button = event.target.closest('[data-run]');
    if (button) run(button.dataset.run, button.dataset.bug);
  });

  form.hidden = false;
  tries.hidden = false;
  // La démo se joue une fois, quand on arrive dessus ; sinon son résultat est déjà affiché.
  if (!calm) {
    screen.replaceChildren();
    new IntersectionObserver(([entry], observer) => {
      if (!entry.isIntersecting) return;
      observer.disconnect();
      if (!screen.childElementCount) run('tack deploy');
    }, { threshold: 0.35 }).observe(root);
  }
})();
