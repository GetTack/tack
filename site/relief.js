// Fond de page : un relief en courbes de niveau, dessiné en caractères.
// Il s'efface sous les textes marqués [data-clear] et suit le défilement,
// sauf pendant une scène épinglée : il reste alors en place avec elle.
{
  const MAX_CLEAR = 8;
  const SHADE = `
uniform float uTime,uWave,uFrom,uTo,uScroll; uniform vec2 uMouse; uniform vec4 uTint; uniform vec4 uClear[${MAX_CLEAR}];
uniform vec4 uForge; uniform vec2 uForgeCell,uForgeFront; uniform float uForgeCols;
float hash(vec2 p){p=fract(p*vec2(123.34,456.21));p+=dot(p,p+45.32);return fract(p.x*p.y);}
float noise(vec2 p){vec2 i=floor(p),f=fract(p);f=f*f*(3.-2.*f);return mix(mix(hash(i),hash(i+vec2(1,0)),f.x),mix(hash(i+vec2(0,1)),hash(i+vec2(1,1)),f.x),f.y);}
float fbm(vec2 p){float v=0.,a=.5;for(int i=0;i<4;i++){v+=a*noise(p);p=p*2.03+17.;a*=.5;}return v;}

// Densité des caractères là où un élément se matérialise ; voir forge.js.
float forge(vec2 q){
  // Cadre arrondi, un peu en retrait : rien ne dépasse de la fenêtre finie.
  vec2 corner=abs(q-(uForge.xy+uForge.zw)*.5)-(uForge.zw-uForge.xy)*.5+.045;
  if(length(max(corner,0.))>.037)return 0.;
  vec2 cell=floor((q-uForge.xy)/uForgeCell), p=cell*vec2(.09,.14);
  float order=(noise(p)*.7+noise(p*2.7+9.)*.3)*.65+cell.x/uForgeCols*.35;
  return smoothstep(0.,1.,(uForgeFront.x-order)/uForgeFront.y);
}

vec4 shade(vec2 uv){
  vec2 q=vec2(uv.x*uAspect,uv.y), s=q+vec2(0.,uScroll); float t=uTime*.055;
  vec2 warp=vec2(fbm(s*1.7+t),fbm(s*1.7+vec2(5.2,1.3)-t))*1.9, drift=vec2(t*.6,0.);
  float height=fbm(s*1.5+warp+drift), slope=clamp((height-fbm((s+.02)*1.5+warp+drift))*9.+.4,0.,1.);
  height+=exp(-dot(q-uMouse,q-uMouse)*16.)*.13;

  // Une onde traverse l'écran et change l'espacement des courbes sur son passage.
  float r=length(q-vec2(uAspect*.68,.42)), front=uWave*1.8*max(uAspect*.6,1.);
  float crest=exp(-pow((r-front)*22.,2.))*(1.-uWave)*step(.001,uWave);
  float line=pow(1.-smoothstep(0.,.42,abs(fract(height*mix(uFrom,uTo,step(r,front)))-.5)),1.3);
  float light=max(0.,line*(.16+.84*slope)+crest*.6-.06)*1.06;

  float open=1.;
  for(int i=0;i<${MAX_CLEAR};i++){vec2 d=max(max(uClear[i].xy-q,q-uClear[i].zw),0.);open*=smoothstep(0.,.13,length(d)+(noise(s*9.)-.5)*.03);}
  vec3 color=mix(mix(vec3(.5,.49,.46),uTint.rgb,slope*line),mix(vec3(1.),uTint.rgb,.5),crest);
  float made=forge(q);
  return vec4(mix(color,uTint.rgb,made),max(light*open,made*(.72+.28*hash(floor(q*90.)))));
}`;

  const canvas = document.querySelector('[data-relief]');
  const calm = matchMedia('(prefers-reduced-motion: reduce)').matches;
  // Un Range mesure le texte lui-même, sans les marges de son bloc.
  const texts = [...document.querySelectorAll('[data-clear]')].map((element) => {
    const range = document.createRange();
    range.selectNodeContents(element);
    return { element, range };
  });
  const WAVE_SECONDS = 3.2;
  const AUTO_WAVE_SECONDS = 14;
  const mouse = [-9, -9];
  const aim = [-9, -9];
  const BLUE = [0.6, 0.77, 1];
  const tint = [...BLUE];
  let tintGoal = BLUE;
  const wave = { from: 7, to: 7, since: -WAVE_SECONDS };

  addEventListener('pointermove', (event) => {
    aim[0] = event.clientX / canvas.clientHeight;
    aim[1] = event.clientY / canvas.clientHeight;
    if (mouse[0] < 0) mouse.splice(0, 2, ...aim);
  });

  function startWave(now = performance.now() / 1000) {
    wave.from = wave.to;
    wave.to = wave.to === 7 ? 11 : 7;
    wave.since = now;
  }

  function clearZones(height) {
    const zones = new Float32Array(MAX_CLEAR * 4).fill(-9);
    let i = 0;
    for (const { element, range } of texts) {
      const box = range.getBoundingClientRect();
      if (box.bottom < -100 || box.top > height + 100 || i === MAX_CLEAR) continue;
      // Un texte encore transparent rétracte sa zone : le relief reste visible.
      const inset = (1 - Number(element.style.opacity || 1)) * 0.4;
      zones.set([box.left / height + inset, box.top / height + inset, box.right / height - inset, box.bottom / height - inset], i++ * 4);
    }
    return zones;
  }

  const pins = calm ? [] : [...document.querySelectorAll('[data-pin]')];
  function visibleScroll() {
    return pins.reduce((total, section) => {
      const box = section.getBoundingClientRect();
      return total - Math.min(Math.max(-box.top, 0), box.height - innerHeight);
    }, scrollY);
  }

  let forging = null;
  function forgeUniforms(height) {
    if (!forging) return { uForge: [-9, -9, -9, -9], uForgeCell: [1, 1], uForgeCols: [1], uForgeFront: [0, 1] };
    const { box, cell, cols, front, band } = forging;
    return {
      uForge: [box.left, box.top, box.right, box.bottom].map((edge) => edge / height),
      uForgeCell: cell.map((side) => side / height),
      uForgeCols: [cols],
      uForgeFront: [front, band],
    };
  }

  function uniforms(now) {
    if (!calm && now - wave.since > AUTO_WAVE_SECONDS && scrollY < innerHeight) startWave(now);
    const k = calm ? 1 : Math.min(1, (now - wave.since) / WAVE_SECONDS);
    for (const axis of [0, 1]) mouse[axis] += (aim[axis] - mouse[axis]) * 0.08;
    tintGoal.forEach((value, i) => { tint[i] += (value - tint[i]) * 0.05; });
    const height = canvas.clientHeight;
    return {
      uTime: [calm ? 20 : now + 20],
      uWave: [1 - (1 - k) ** 2],
      uFrom: [wave.from],
      uTo: [wave.to],
      uScroll: [(visibleScroll() / height) * 0.35],
      uMouse: calm ? [-9, -9] : mouse,
      uTint: [...tint, 1],
      uClear: clearZones(height),
      ...forgeUniforms(height),
    };
  }

  const isPinned = () => pins.some((section) => {
    const box = section.getBoundingClientRect();
    return box.top <= 0 && box.bottom >= innerHeight;
  });
  // Pendant une scène épinglée, le fond ne doit pas changer de motif.
  window.reliefWave = () => { if (!isPinned()) startWave(); };
  // Condense les caractères dans un cadre ; null pour arrêter.
  window.reliefForge = (state) => { forging = state; };
  // Teinte des crêtes, de 0 à 1 par composante ; sans argument, le bleu d'origine.
  window.reliefTint = (rgb = BLUE) => { tintGoal = rgb; };
  window.asciiCanvas(canvas, SHADE, uniforms);
}
