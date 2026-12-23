// Matérialisation : les caractères du fond se condensent à l'endroit d'un
// élément, puis chaque petite case devient l'élément. À l'envers, il se défait.
// Le relief dessine les caractères (relief.js) ; ici, on découpe l'élément.
window.forge = (() => {
  const CELL = [14, 22]; // deux caractères du fond sur deux
  const BAND = 0.34; // part de l'effet où une case n'est encore que caractères
  const SECONDS = 1.3;

  // Mêmes fonctions que dans le shader de relief.js : les deux doivent
  // donner le même ordre d'apparition.
  const fract = (x) => x - Math.floor(x);
  function hash(x, y) {
    let [a, b] = [fract(x * 123.34), fract(y * 456.21)];
    const d = a * (a + 45.32) + b * (b + 45.32);
    [a, b] = [a + d, b + d];
    return fract(a * b);
  }
  function noise(x, y) {
    const [i, j] = [Math.floor(x), Math.floor(y)];
    const [u, v] = [x - i, y - j].map((f) => f * f * (3 - 2 * f));
    const top = hash(i, j) * (1 - u) + hash(i + 1, j) * u;
    const bottom = hash(i, j + 1) * (1 - u) + hash(i + 1, j + 1) * u;
    return top * (1 - v) + bottom * v;
  }
  const order = (col, row, cols) => {
    const [x, y] = [col * 0.09, row * 0.14];
    return (noise(x, y) * 0.7 + noise(x * 2.7 + 9, y * 2.7 + 9) * 0.3) * 0.65 + (col / cols) * 0.35;
  };

  return function forge(element) {
    let amount = 0;
    let last = 0;
    let drawn = -1;
    let grid = { width: 0, height: 0 };

    function measure() {
      const { offsetWidth: width, offsetHeight: height } = element;
      if (width === grid.width && height === grid.height) return;
      const [cols, rows] = [Math.ceil(width / CELL[0]), Math.ceil(height / CELL[1])];
      const cells = Float32Array.from({ length: cols * rows }, (_, i) => order(i % cols, Math.floor(i / cols), cols));
      grid = { width, height, cols, rows, cells };
      drawn = -1;
    }

    // Les cases voisines d'une même ligne ne forment qu'un rectangle.
    function clip(front) {
      let path = '';
      for (let row = 0; row < grid.rows; row++) {
        let start = -1;
        for (let col = 0; col <= grid.cols; col++) {
          const solid = col < grid.cols && grid.cells[row * grid.cols + col] < front - BAND;
          if (solid && start < 0) start = col;
          if (!solid && start >= 0) {
            path += `M${start * CELL[0]} ${row * CELL[1]}H${col * CELL[0]}V${(row + 1) * CELL[1]}H${start * CELL[0]}Z`;
            start = -1;
          }
        }
      }
      return `path("${path || 'M0 0Z'}")`;
    }

    return function step(now, shown) {
      const elapsed = Math.min(0.05, (now - last) / 1000);
      last = now;
      amount = Math.min(1, Math.max(0, amount + (shown ? elapsed : -elapsed) / SECONDS));
      measure();
      const resting = amount === 0 || amount === 1;
      const front = amount * (1 + BAND);
      window.reliefForge(resting ? null : { box: element.getBoundingClientRect(), cell: CELL, cols: grid.cols, front, band: BAND });
      if (amount === drawn) return;
      drawn = amount;
      element.style.clipPath = amount === 1 ? 'none' : clip(front);
    };
  };
})();
