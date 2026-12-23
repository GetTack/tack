// « Ce qui se passe » : la section reste à l'écran et le défilement joue un
// déploiement qui casse après la bascule. Sans mouvement, la feuille de style
// montre six cartes.
{
  const section = document.querySelector('[data-how]');
  const stage = section.querySelector('.stage');
  const canvas = stage.querySelector('[data-stream]');
  const ctx = canvas.getContext('2d');
  const steps = [...section.querySelectorAll('li')];
  const visitors = stage.querySelector('.stage__visitors');
  const [older, newer] = ['old', 'new'].map((name) => stage.querySelector(`[data-version="${name}"]`));
  const bars = [...newer.querySelectorAll('i')];
  const toast = stage.querySelector('.stage__toast');
  const line = stage.querySelector('[data-line]');
  const check = stage.querySelector('.check');
  const asking = check.querySelector('[data-asking]');
  const received = check.querySelector('[data-received]');
  const verdictText = check.querySelector('[data-verdict]');
  const tries = [...check.querySelectorAll('.check__tries i')];

  const WHITE = [255, 250, 240];
  const RED = [255, 100, 80];
  const GREEN = [143, 226, 176];
  const TINTS = [undefined, [0.4, 0.62, 1], [0.5, 0.7, 1], [0.6, 0.77, 1], [0.85, 0.9, 1], [0.56, 0.89, 0.69]];
  const GLYPHS = '.:-+*x#%@';
  const PARTICLES = 620;
  const BAR_TIMES = [[1.15, 1.45], [1.5, 1.75], [1.8, 2.75]];
  const clamp = (v) => Math.min(1, Math.max(0, v));
  const ease = (v, from, to) => { const k = clamp((v - from) / (to - from)); return k * k * (3 - 2 * k); };
  const mix = (a, b, k) => a + (b - a) * k;
  const seed = (i) => { const v = Math.sin(i * 127.1) * 43758.5453; return v - Math.floor(v); };
  const particles = Array.from({ length: PARTICLES }, (_, i) => ({ start: seed(i), side: (seed(i + 900) + seed(i + 1900)) - 1, speed: 0.13 + seed(i + 2900) * 0.09 }));

  // Les deux contrôles : quand ils se jouent, et ce que répond la version.
  const TEST = { title: 'tack teste', from: 2.2, to: 2.75, shown: [2, 2.12], hidden: [2.92, 3.04], codes: [200] };
  const WATCH = { title: 'tack surveille', from: 4.12, to: 4.85, shown: [4, 4.1], hidden: [5.04, 5.16], codes: [200, 200, 502, 502, 502] };

  let current = -1;
  let size;

  function measure() {
    const ratio = Math.min(devicePixelRatio, 2);
    const box = (el) => ({ x: el.offsetLeft + el.offsetWidth / 2, top: el.offsetTop, bottom: el.offsetTop + el.offsetHeight });
    canvas.width = stage.clientWidth * ratio;
    canvas.height = stage.clientHeight * ratio;
    ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
    size = { width: stage.clientWidth, height: stage.clientHeight, from: box(visitors), old: box(older), new: box(newer), check: box(check), probe: newer.offsetLeft + newer.offsetWidth * 0.82 };
  }

  function setText(element, text) {
    if (element.textContent !== text) element.textContent = text;
  }

  // Chaque question part de tack puis sa réponse remonte : k vaut 1 par échange.
  function inspect(s) {
    const { title, from, to, shown, hidden, codes } = s < 3.5 ? TEST : WATCH;
    const k = clamp((s - from) / (to - from)) * codes.length;
    const answers = codes.slice(0, Math.floor(k + 0.5));
    return {
      title, codes, k,
      code: answers.at(-1),
      failures: answers.filter((code) => code !== 200).length,
      shown: ease(s, ...shown) * (1 - ease(s, ...hidden)),
    };
  }

  function terminalLine(s, failures) {
    if (s < 0.95) return 'tack deploy'.slice(0, Math.floor(s * 14));
    if (s < 1.45) return 'build…';
    if (s < 1.8) return 'migrate…';
    if (s < 2.75) return 'trial…';
    if (s < 3) return 'trial OK 6s';
    if (s < 3.6) return 'switch…';
    if (s < 4) return 'switch OK 0s';
    if (!failures) return 'watch…';
    if (s < 5.05) return 'check http : statut 502 (attendu : 200)';
    if (s < 5.5) return 'rollback vers e4f5a6b';
    return 'ROLLED_BACK en 1m27s';
  }

  function showCheck({ title, code, failures, shown }) {
    check.style.opacity = shown;
    check.style.scale = mix(0.88, 1, shown);
    check.classList.toggle('is-ko', failures > 0);
    check.classList.toggle('is-ok', code === 200);
    setText(asking, title);
    setText(received, code ? String(code) : '…');
    const verdict = failures === 3 ? '3 échecs : retour' : failures ? `échec ${failures} sur 3` : code ? 'elle répond' : 'en attente';
    setText(verdictText, verdict);
    tries.forEach((dot, i) => { dot.className = i < failures ? 'is-ko' : code === 200 ? 'is-ok' : ''; });
  }

  function showState(s) {
    const inspection = inspect(s);
    const back = s >= 5.2;
    const switched = s > 3.35 && !back;
    const down = switched && inspection.failures > 0;
    const trial = s > 1.8 && !switched && !back;
    older.dataset.state = switched ? 'standby' : back ? 'ok' : 'live';
    newer.dataset.state = back ? 'out' : down ? 'ko' : switched ? 'live' : trial ? 'trial' : 'building';
    setText(older.children[1], switched ? 'tourne encore' : 'en ligne, répond 200');
    setText(newer.children[1], back ? 'retirée' : down ? 'en ligne, répond 502' : switched ? 'en ligne' : trial ? 'à l’essai, sans visiteurs' : 'en préparation');
    const arrival = ease(s, 0.85, 1.15);
    newer.style.opacity = arrival;
    newer.style.translate = `0 ${(1 - arrival) * 60}px`;
    BAR_TIMES.forEach(([from, to], i) => bars[i].style.setProperty('--done', clamp((s - from) / (to - from))));
    showCheck(inspection);
    const notice = ease(s, 5.45, 5.62);
    toast.style.opacity = notice;
    toast.style.scale = mix(0.85, 1, notice);
    setText(line, terminalLine(s, inspection.failures));

    const step = Math.min(steps.length - 1, Math.floor(s));
    steps.forEach((item, i) => item.style.setProperty('--progress', clamp(s - i)));
    if (step === current) return;
    current = step;
    steps.forEach((item, i) => item.classList.toggle('is-active', i === step));
    window.reliefTint(TINTS[step]);
  }

  // Le flux de visiteurs : des caractères qui coulent vers la version en ligne.
  function drawStream(s, time) {
    const swing = ease(s, 3.1, 3.55) - ease(s, 5.05, 5.4);
    const bad = ease(s, 4.44, 4.5) * (1 - ease(s, 5.05, 5.35));
    const good = ease(s, 5.25, 5.5);
    const color = WHITE.map((v, i) => Math.round(mix(mix(v, RED[i], bad), GREEN[i], good)));
    const x0 = size.from.x;
    const y0 = size.from.bottom + 6;
    const x1 = mix(size.old.x, size.new.x, swing);
    const y1 = mix(size.old.top, size.new.top, swing) - 6;
    const middle = (y0 + y1) / 2;
    ctx.clearRect(0, 0, size.width, size.height);
    ctx.font = '500 12px "Geist Mono"';
    ctx.textAlign = 'center';
    ctx.textBaseline = 'middle';
    ctx.fillStyle = `rgb(${color})`;
    for (const { start, side, speed } of particles) {
      const u = (start + time * speed) % 1;
      const v = 1 - u;
      const [a, b, c, d] = [v * v * v, 3 * v * v * u, 3 * v * u * u, u * u * u];
      const width = mix(26, 64, Math.sin(Math.PI * u)) * (1 + bad * 0.25 * Math.sin(time * 30 + start * 40));
      const density = 1 - Math.abs(side);
      ctx.globalAlpha = Math.min(1, u * 8, v * 8) * (0.25 + 0.75 * density);
      ctx.fillText(GLYPHS[Math.floor(density * 8.99)], x0 * (a + b) + x1 * (c + d) + side * width, y0 * a + middle * (b + c) + y1 * d);
    }
    ctx.globalAlpha = 1;
  }

  // La sonde de tack : la question descend vers la version, la réponse remonte.
  function drawProbe(s) {
    const { k, codes, shown } = inspect(s);
    if (!shown) return;
    const top = size.check.bottom + 8;
    const bottom = size.new.top - 8;
    const done = k === codes.length;
    const phase = done ? 1 : k % 1;
    const answering = phase >= 0.5;
    const travel = answering ? phase * 2 - 1 : phase * 2;
    const y = answering ? mix(bottom, top, travel) : mix(top, bottom, travel);
    ctx.globalAlpha = shown * 0.55;
    ctx.fillStyle = 'rgb(134, 183, 255)';
    for (let dot = top; dot <= bottom; dot += 11) ctx.fillText(':', size.probe, dot);
    ctx.globalAlpha = shown;
    ctx.font = '600 15px "Geist Mono"';
    const code = codes[Math.min(codes.length - 1, Math.floor(k))];
    const text = answering ? String(code) : 'GET';
    const width = ctx.measureText(text).width + 18;
    ctx.fillStyle = !answering ? 'rgb(134, 183, 255)' : `rgb(${code === 200 ? GREEN : RED})`;
    ctx.beginPath();
    ctx.roundRect(size.probe - width / 2, Math.min(bottom - 13, Math.max(top + 13, y)) - 13, width, 26, 13);
    ctx.fill();
    ctx.fillStyle = '#000';
    ctx.fillText(text, size.probe, Math.min(bottom - 13, Math.max(top + 13, y)) + 1);
    ctx.globalAlpha = 1;
  }

  window.pinScene(section, {
    units: steps.length,
    resize: measure,
    draw(position, now) {
      showState(position);
      drawStream(position, now / 1000);
      drawProbe(position);
    },
    leave() {
      current = -1;
      window.reliefTint();
    },
  });
}
