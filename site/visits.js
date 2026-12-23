// « Vos visiteurs » : un carré par visite, à la couleur de la version qui a
// répondu, rouge si elle est ratée. terminal.js pilote les versions par
// window.tackTrack.
window.tackTrack = (() => {
  const panel = document.querySelector('[data-visits]');
  const canvas = panel.querySelector('canvas');
  const ctx = canvas.getContext('2d');
  const [liveName, liveState, trialText, okCount, koCount] = ['live', 'state', 'trial', 'ok', 'ko'].map((name) => panel.querySelector(`[data-${name}]`));
  const calm = matchMedia('(prefers-reduced-motion: reduce)').matches;
  const COLORS = ['#ffffff', '#86b7ff'];
  const KO = '#ff6a55';
  const EVERY = 85; // ms entre deux visites
  const POP = 260;

  const versions = [{ tag: liveName.textContent, color: COLORS[0] }, { tag: '', color: COLORS[1] }];
  let live = 0;
  let broken = false;
  let deploying = false;
  let visits = [];
  const counts = { ok: 0, ko: 0 };
  let grid;
  let nextVisit = 0;

  function measure() {
    const ratio = Math.min(devicePixelRatio, 2);
    const { clientWidth: width, clientHeight: height } = canvas;
    canvas.width = width * ratio;
    canvas.height = height * ratio;
    ctx.setTransform(ratio, 0, 0, ratio, 0, 0);
    const cols = Math.max(1, Math.floor(width / 21));
    const pitch = width / cols;
    grid = { width, height, cols, pitch, capacity: cols * Math.max(1, Math.floor(height / pitch)) };
    trim();
  }

  // Grille pleine : la plus ancienne ligne s'en va.
  function trim() {
    while (visits.length > grid.capacity) visits.splice(0, grid.cols);
  }

  function visit(now) {
    visits.push({ color: broken ? KO : versions[live].color, at: now });
    counts[broken ? 'ko' : 'ok'] += 1;
    okCount.textContent = counts.ok;
    koCount.textContent = counts.ko;
    trim();
  }

  function draw(now) {
    const size = grid.pitch - 5;
    ctx.clearRect(0, 0, grid.width, grid.height);
    visits.forEach(({ color, at }, i) => {
      const k = calm ? 1 : Math.min(1, Math.max(0, (now - at) / POP));
      const side = size * (1 - (1 - k) ** 3);
      const x = (i % grid.cols + 0.5) * grid.pitch;
      const y = (Math.floor(i / grid.cols) + 0.5) * grid.pitch;
      ctx.fillStyle = color;
      ctx.beginPath();
      ctx.roundRect(x - side / 2, y - side / 2, side, side, side * 0.3);
      ctx.fill();
    });
  }

  function showLive(text) {
    liveName.textContent = versions[live].tag;
    liveState.textContent = text;
    panel.style.setProperty('--version', broken ? KO : versions[live].color);
  }
  function showOther(text, look = '') {
    trialText.textContent = text;
    trialText.className = look;
  }
  const other = () => versions[1 - live];
  function swap() {
    live = 1 - live;
    broken = false;
    window.reliefWave();
  }

  measure();
  for (let i = 0; i < grid.cols * 2; i++) visit(-POP);
  draw(0);
  new ResizeObserver(() => { measure(); draw(performance.now()); }).observe(canvas);
  let frame = 0;
  const loop = (now) => {
    frame = requestAnimationFrame(loop);
    // Sans mouvement, les visites n'avancent que pendant un déploiement.
    if (now >= nextVisit && (!calm || deploying)) {
      visit(now);
      nextVisit = now + EVERY;
    }
    draw(now);
  };
  new IntersectionObserver(([entry]) => {
    cancelAnimationFrame(frame);
    if (entry.isIntersecting) frame = requestAnimationFrame(loop);
  }).observe(panel);

  return {
    prepare(tag) {
      deploying = true;
      other().tag = tag;
      showOther(`${tag} se prépare`);
    },
    trial(tag) {
      deploying = true;
      other().tag = tag;
      showOther(`${tag} à l’essai, sans visiteurs`, 'is-trial');
    },
    failTrial: () => showOther(`${other().tag} ne répond pas, personne ne l’a vue`, 'is-ko'),
    discard() {
      deploying = false;
      showOther(`${other().tag} retirée`);
    },
    activate() {
      swap();
      showLive('en ligne, surveillée');
      showOther(`${other().tag} tourne encore, au cas où`, 'is-ready');
    },
    confirm() {
      deploying = false;
      showLive('en ligne');
      showOther(`${other().tag} arrêtée`);
    },
    fail() {
      broken = true;
      showLive('en ligne, répond 502');
      showOther(`tack vérifie, et teste aussi ${other().tag}`, 'is-ready');
    },
    restore() {
      swap();
      showLive('de retour en ligne');
    },
  };
})();
