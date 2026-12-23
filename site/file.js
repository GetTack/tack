// tack.yml dans un éditeur : l'accolade glisse d'un bloc à
// l'autre, la carte explique, et l'arborescence allume les fichiers concernés.
{
  const section = document.querySelector('#fichier');
  const ide = section.querySelector('[data-ide]');
  const code = ide.querySelector('.ide__code');
  const blocks = [...ide.querySelectorAll('pre')];
  const card = ide.querySelector('.ide__card');
  const notes = [...card.querySelectorAll('.ide__note')];
  const files = [...ide.querySelectorAll('[data-file]')];
  const brace = ide.querySelector('.ide__brace');
  const line = ide.querySelector('[data-line]');
  const crumb = ide.querySelector('[data-crumb]');
  const path = brace.querySelector('path');
  const mix = (a, b, k) => a + (b - a) * k;
  const materialize = window.forge(ide);
  let spans = [];
  let size;
  let current = -1;

  ide.querySelector('[data-copy-file]').dataset.copy = `${blocks.map((block) => block.textContent).join('\n')}\n`;

  let number = 0;
  const firstLines = blocks.map((block) => {
    const first = number + 1;
    const lines = block.textContent.split('\n').length;
    block.dataset.lines = Array.from({ length: lines }, () => ++number).join('\n');
    return first;
  });

  // Aller droit à une explication, sans tout faire défiler.
  function show(index) {
    if (matchMedia('(prefers-reduced-motion: reduce)').matches) {
      notes[index].scrollIntoView({ block: 'center' });
      return;
    }
    const step = (section.offsetHeight - innerHeight) / blocks.length;
    scrollTo({ top: section.offsetTop + step * (index + 0.35) });
  }
  const jumps = blocks.map((block, index) => {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'ide__jump';
    button.setAttribute('aria-label', `Expliquer ${block.dataset.path}`);
    button.addEventListener('click', () => show(index));
    block.append(button);
    return button;
  });
  for (const file of files) {
    const button = document.createElement('button');
    button.type = 'button';
    button.append(...file.childNodes);
    button.addEventListener('click', () => show(blocks.findIndex((block) => block.dataset.files.split(' ').includes(file.dataset.file))));
    file.append(button);
  }

  // Positions relatives à .ide__code.
  function measure() {
    spans = blocks.map((block) => {
      const top = block.offsetTop;
      return [top + 4, top + block.offsetHeight - 4];
    });
    const notesBox = card.parentElement;
    size = { width: brace.clientWidth, height: brace.clientHeight, notes: notes.map((note) => note.offsetHeight), below: notesBox.offsetTop > code.offsetTop };
  }

  function bracePath(top, bottom) {
    const middle = (top + bottom) / 2;
    const { width, height, below } = size;
    const tip = below ? Math.min(width * 0.75, 34) : width;
    const spine = below ? tip * 0.5 : width * 0.32;
    const r = Math.min(spine, (bottom - top) / 4);
    const half = `M0 ${top}Q${spine} ${top} ${spine} ${top + r}V${middle - r}Q${spine} ${middle} ${tip} ${middle}Q${spine} ${middle} ${spine} ${middle + r}V${bottom - r}Q${spine} ${bottom} 0 ${bottom}`;
    return below ? `${half}M${tip} ${middle}V${height}` : half;
  }

  // La fenêtre se forme quand la section arrive et se défait quand elle part.
  function isShown() {
    const box = section.getBoundingClientRect();
    return box.top < innerHeight * 0.4 && box.bottom > innerHeight * 0.85;
  }

  function activate(index) {
    current = index;
    [blocks, notes].forEach((list) => list.forEach((element, i) => element.classList.toggle('is-active', i === index)));
    jumps.forEach((jump, i) => jump.setAttribute('aria-current', i === index));
    line.textContent = `Ligne ${firstLines[index]}`;
    crumb.textContent = blocks[index].dataset.path;
    const lit = blocks[index].dataset.files.split(' ');
    files.forEach((file) => file.classList.toggle('is-lit', lit.includes(file.dataset.file)));
  }

  window.pinScene(section, {
    units: blocks.length,
    resize: measure,
    draw(s, now) {
      materialize(now, isShown());
      const index = Math.min(blocks.length - 1, Math.floor(s));
      // L'accolade tient sur le bloc puis glisse vers le suivant en fin d'étape.
      const next = Math.min(blocks.length - 1, index + 1);
      const k = Math.min(1, Math.max(0, (s - index - 0.72) / 0.28));
      const slide = k * k * (3 - 2 * k);
      const [top, bottom] = [0, 1].map((edge) => mix(spans[index][edge], spans[next][edge], slide));
      path.setAttribute('d', bracePath(top, bottom));
      code.style.setProperty('--from', `${top - 4}px`);
      code.style.setProperty('--size', `${bottom - top + 8}px`);
      // La carte prend la hauteur de son explication ; sous le code, elle est fixe.
      const height = mix(size.notes[index], size.notes[next], slide);
      if (size.below) card.style.removeProperty('--h');
      else card.style.setProperty('--h', `${height}px`);
      const y = Math.min(size.height - height - 12, Math.max(12, (top + bottom - height) / 2));
      card.style.setProperty('--y', `${y}px`);
      const active = slide > 0.5 ? next : index;
      if (active !== current) activate(active);
    },
  });
}
