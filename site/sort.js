// « Le tri » : des versions arrivent, tack les interroge ; elles restent ou repartent.
{
  const canvas = document.querySelector('[data-sort]');
  const ctx = canvas.getContext('2d');
  const calm = matchMedia('(prefers-reduced-motion: reduce)').matches;
  const GLYPHS = '.:-=+*x#%@';
  const VERSIONS = [['9c1d07e', true], ['e4f5a6b', true], ['a1b2c3d', false], ['dc4915f', true], ['7b20e1c', false]];
  const GAP = 2.9; // secondes entre deux versions
  const LIFE = 8.4;
  const WHITE = [255, 255, 255], BLUE = [134, 183, 255], GREEN = [143, 226, 176], RED = [255, 106, 85];
  const smooth = (v, a, b) => { const k = Math.min(1, Math.max(0, (v - a) / (b - a))); return k * k * (3 - 2 * k); };
  const mix = (a, b, k) => a + (b - a) * k;
  const blend = (a, b, k) => `rgb(${a.map((v, i) => Math.round(mix(v, b[i], k)))})`;
  const seed = (i) => { const v = Math.sin(i * 127.1) * 43758.5453; return v - Math.floor(v); };
  const dots = Array.from({ length: 330 }, (_, i) => ({ r: Math.sqrt(seed(i)), a: seed(i + 500) * 6.283, lag: seed(i + 1500) }));
  let W, H, unit;
  const measure = () => { const d = Math.min(devicePixelRatio, 2); W = canvas.clientWidth; H = canvas.clientHeight; canvas.width = W * d; canvas.height = H * d; ctx.setTransform(d, 0, 0, d, 0, 0); unit = Math.min(W * 0.13, H * 0.21, 110); };

  // Trajet d'une version, p de 0 à 1 : arrivée, vérification, puis sortie.
  function place(p, good) {
    const cx = W / 2, cy = H * 0.42;
    if (p < 0.4) { const k = smooth(p, 0, 0.4); return [mix(-unit * 1.6, cx, k), cy]; }
    if (p < 0.6) return [cx, cy];
    const k = smooth(p, 0.6, 1);
    if (good) return [mix(cx, W + unit * 1.6, k), cy];
    return [mix(cx, -unit * 1.6, k * k), cy + Math.sin(Math.min(1, k * 1.5) * Math.PI / 2) * H * 0.3];
  }

  function draw(now) {
    ctx.clearRect(0, 0, W, H);
    ctx.textAlign = 'center'; ctx.textBaseline = 'middle';
    const cx = W / 2, cy = H * 0.42;
    let ring = [BLUE, 0];
    const first = Math.floor((now - LIFE) / GAP) + 1;
    for (let n = first; n * GAP <= now; n++) {
      const [hash, good] = VERSIONS[((n % VERSIONS.length) + VERSIONS.length) % VERSIONS.length];
      const p = (now - n * GAP) / LIFE;
      const verdict = smooth(p, 0.54, 0.6);
      const color = good ? GREEN : RED;
      if (p > 0.38 && p < 0.72) ring = [color, verdict * (1 - smooth(p, 0.64, 0.72))];
      ctx.fillStyle = blend(WHITE, color, verdict);
      ctx.font = '500 12px "Geist Mono"';
      const shake = good ? 0 : verdict * (1 - smooth(p, 0.62, 0.72)) * 7;
      for (const dot of dots) {
        const [x, y] = place(Math.max(0, p - dot.lag * 0.035), good);
        const angle = dot.a + now * 0.5;
        const px = x + Math.cos(angle) * dot.r * unit * 0.74 + Math.sin(now * 60 + dot.a * 9) * shake;
        const py = y + Math.sin(angle) * dot.r * unit * 0.74;
        const light = 1 - dot.r * 0.75;
        ctx.globalAlpha = 0.3 + 0.7 * light;
        ctx.fillText(GLYPHS[Math.min(9, Math.floor(light * 10))], px, py);
      }
      const [x, y] = place(Math.max(0, p - 0.0175), good);
      // Sur petit écran, seule la version dans l'anneau garde son nom.
      ctx.globalAlpha = W < 600 ? smooth(p, 0.33, 0.4) * (1 - smooth(p, 0.62, 0.68)) : 1;
      ctx.font = `600 ${Math.max(13, unit * 0.2)}px "Geist Mono"`;
      ctx.fillText(verdict > 0.5 ? `${hash} ${good ? '200' : '502'}` : hash, x, y + unit * mix(1.52, 1.02, smooth(p, 0.62, 0.74)) + 8);
    }
    // L'anneau de tack : il tourne, et prend la couleur du verdict.
    ctx.fillStyle = blend(BLUE, ring[0], ring[1]);
    ctx.font = '600 14px "Geist Mono"';
    const turns = Math.round(unit * 0.62);
    for (let row = 0; row < 3; row++) for (let i = 0; i < turns; i++) {
      const angle = (i / turns) * 6.283 + now * (row % 2 ? -0.22 : 0.22);
      const wave = 0.5 + 0.5 * Math.sin(angle * 3 - now * 2.4 + row);
      const radius = unit * (1.02 + row * 0.12) + ring[1] * unit * 0.1;
      ctx.globalAlpha = 0.35 + 0.65 * wave;
      ctx.fillText(GLYPHS[3 + Math.floor(wave * 6.9)], cx + Math.cos(angle) * radius, cy + Math.sin(angle) * radius);
    }
    ctx.globalAlpha = 1;
    ctx.font = `600 ${Math.max(18, unit * 0.34)}px "Geist Mono"`;
    ctx.fillText('tack', cx, cy - unit * 1.62);
  }
  measure();
  new ResizeObserver(() => { measure(); if (calm) draw(20.5); }).observe(canvas);
  if (calm) document.fonts.ready.then(() => draw(20.5));
  else {
    let frame = 0;
    const loop = (t) => { frame = requestAnimationFrame(loop); draw(t / 1000 + 20); };
    new IntersectionObserver(([e]) => { cancelAnimationFrame(frame); if (e.isIntersecting) frame = requestAnimationFrame(loop); }).observe(canvas);
  }
}
