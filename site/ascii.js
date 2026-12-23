// Rendu en caractères sur GPU (WebGL2).
// Passe 1 : le shader `shade` donne à chaque cellule une couleur et un caractère.
// Passe 2 : le caractère est lu dans un atlas dessiné avec la police de la page.
window.asciiCanvas = (() => {
  const RAMP = ' .,:;-~+=xoXO%#@';
  const CELL = [7, 11]; // en pixels CSS
  const FONT = '"Geist Mono"';
  const calm = matchMedia('(prefers-reduced-motion: reduce)').matches;

  const VERTEX = '#version 300 es\nvoid main(){vec2 p=vec2((gl_VertexID<<1)&2,gl_VertexID&2);gl_Position=vec4(p*2.-1.,0,1);}';
  const PAINT = `#version 300 es
precision highp float; out vec4 o; uniform sampler2D uField,uAtlas; uniform vec2 uPx; uniform float uH,uRows;
void main(){
  vec2 q=vec2(gl_FragCoord.x,uH-gl_FragCoord.y), c=floor(q/uPx);
  vec4 v=texelFetch(uField,ivec2(int(c.x),int(uRows-1.-c.y)),0);
  float glyph=floor(v.a*255.+.5);
  float ink=texelFetch(uAtlas,ivec2(q-c*uPx)+ivec2(int(glyph*uPx.x),0),0).a;
  o=vec4(v.rgb*ink,ink);
}`;
  // `shade` renvoie couleur + densité 0..1.
  const field = (shade) => `#version 300 es
precision highp float; out vec4 o; uniform vec2 uGrid; uniform float uAspect;
${shade}
void main(){
  vec2 uv=vec2(gl_FragCoord.x,uGrid.y-gl_FragCoord.y)/uGrid;
  vec4 c=clamp(shade(uv),0.,1.);
  o=vec4(c.rgb,floor(c.a*${RAMP.length - 1}.+.5)/255.);
}`;

  function compile(gl, fragment) {
    const program = gl.createProgram();
    for (const [type, source] of [[gl.VERTEX_SHADER, VERTEX], [gl.FRAGMENT_SHADER, fragment]]) {
      const shader = gl.createShader(type);
      gl.shaderSource(shader, source);
      gl.compileShader(shader);
      if (!gl.getShaderParameter(shader, gl.COMPILE_STATUS)) throw new Error(gl.getShaderInfoLog(shader));
      gl.attachShader(program, shader);
    }
    gl.linkProgram(program);
    const names = {};
    return { program, at: (name) => (names[name] ??= gl.getUniformLocation(program, name)) };
  }

  function drawGlyphs(chars, w, h) {
    const canvas = document.createElement('canvas');
    canvas.width = w * chars.length;
    canvas.height = h;
    const ctx = canvas.getContext('2d', { willReadFrequently: true });
    ctx.font = `500 ${h * 0.92}px ${FONT}`;
    ctx.textAlign = 'center';
    ctx.textBaseline = 'middle';
    ctx.fillStyle = '#fff';
    chars.forEach((char, i) => {
      ctx.save();
      ctx.beginPath();
      ctx.rect(i * w, 0, w, h);
      ctx.clip();
      ctx.fillText(char, (i + 0.5) * w, h * 0.54);
      ctx.restore();
    });
    return { canvas, ctx };
  }

  // Trie les caractères du plus vide au plus encré, pour un dégradé régulier.
  function sortByInk(chars, w, h) {
    const { ctx } = drawGlyphs(chars, w, h);
    const ink = (i) => ctx.getImageData(i * w, 0, w, h).data.reduce((sum, v, j) => (j % 4 === 3 ? sum + v : sum), 0);
    return chars.map((char, i) => [char, ink(i)]).sort((a, b) => a[1] - b[1]).map(([char]) => char);
  }

  // uniforms(maintenant) renvoie { nom: tableau } : 1 valeur → float, 2 → vec2, 4 et plus → vec4[].
  return async function asciiCanvas(canvas, shade, uniforms) {
    const gl = canvas.getContext('webgl2');
    if (!gl) return;
    await document.fonts.load(`500 12px ${FONT}`);
    const scene = compile(gl, field(shade));
    const paint = compile(gl, PAINT);
    const cells = gl.createTexture();
    const atlas = gl.createTexture();
    const target = gl.createFramebuffer();
    let w, h, cols, rows;

    function upload(texture, ...image) {
      gl.bindTexture(gl.TEXTURE_2D, texture);
      gl.texImage2D(gl.TEXTURE_2D, 0, gl.RGBA, ...image);
      for (const key of [gl.TEXTURE_MIN_FILTER, gl.TEXTURE_MAG_FILTER]) gl.texParameteri(gl.TEXTURE_2D, key, gl.NEAREST);
      for (const key of [gl.TEXTURE_WRAP_S, gl.TEXTURE_WRAP_T]) gl.texParameteri(gl.TEXTURE_2D, key, gl.CLAMP_TO_EDGE);
    }

    function resize() {
      const ratio = Math.min(devicePixelRatio, 2);
      w = Math.round(CELL[0] * ratio);
      h = Math.round(CELL[1] * ratio);
      canvas.width = Math.max(w, Math.round(canvas.clientWidth * ratio));
      canvas.height = Math.max(h, Math.round(canvas.clientHeight * ratio));
      cols = Math.ceil(canvas.width / w);
      rows = Math.ceil(canvas.height / h);
      const chars = sortByInk([...RAMP], w, h);
      upload(atlas, gl.RGBA, gl.UNSIGNED_BYTE, drawGlyphs(chars, w, h).canvas);
      upload(cells, cols, rows, 0, gl.RGBA, gl.UNSIGNED_BYTE, null);
      gl.bindFramebuffer(gl.FRAMEBUFFER, target);
      gl.framebufferTexture2D(gl.FRAMEBUFFER, gl.COLOR_ATTACHMENT0, gl.TEXTURE_2D, cells, 0);
    }

    function render(now) {
      const values = uniforms(now / 1000);
      gl.activeTexture(gl.TEXTURE1);
      gl.bindTexture(gl.TEXTURE_2D, atlas);
      gl.activeTexture(gl.TEXTURE0);
      gl.bindTexture(gl.TEXTURE_2D, null);
      gl.bindFramebuffer(gl.FRAMEBUFFER, target);
      gl.viewport(0, 0, cols, rows);
      gl.useProgram(scene.program);
      gl.uniform2f(scene.at('uGrid'), cols, rows);
      gl.uniform1f(scene.at('uAspect'), canvas.width / canvas.height);
      for (const [name, value] of Object.entries(values)) {
        const set = value.length === 1 ? 'uniform1fv' : value.length === 2 ? 'uniform2fv' : 'uniform4fv';
        gl[set](scene.at(name), value);
      }
      gl.drawArrays(gl.TRIANGLES, 0, 3);
      gl.bindFramebuffer(gl.FRAMEBUFFER, null);
      gl.viewport(0, 0, canvas.width, canvas.height);
      gl.bindTexture(gl.TEXTURE_2D, cells);
      gl.useProgram(paint.program);
      gl.uniform1i(paint.at('uField'), 0);
      gl.uniform1i(paint.at('uAtlas'), 1);
      gl.uniform2f(paint.at('uPx'), w, h);
      gl.uniform1f(paint.at('uH'), canvas.height);
      gl.uniform1f(paint.at('uRows'), rows);
      gl.drawArrays(gl.TRIANGLES, 0, 3);
    }

    // En mouvement réduit, on ne redessine que si la page a défilé, ou quatre
    // fois par seconde pour suivre un changement d'état.
    let frame = 0;
    let last = 0;
    let scrolled = -1;
    const loop = (now) => {
      frame = requestAnimationFrame(loop);
      if (calm && now - last < 250 && scrolled === scrollY) return;
      last = now;
      scrolled = scrollY;
      render(now);
    };
    resize();
    new ResizeObserver(resize).observe(canvas);
    new IntersectionObserver(([entry]) => {
      cancelAnimationFrame(frame);
      if (entry.isIntersecting) frame = requestAnimationFrame(loop);
    }).observe(canvas);
  };
})();
