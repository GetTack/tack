// Scène épinglée : la section reste à l'écran pendant que le défilement fait
// avancer `position` de 0 à `units`, avec un léger amorti.
window.pinScene = (section, { units, draw, resize = () => {}, leave = () => {} }) => {
  if (matchMedia('(prefers-reduced-motion: reduce)').matches) return;
  const EASING = 0.14;
  let position = 0;
  let frame = 0;
  const loop = (now) => {
    frame = requestAnimationFrame(loop);
    const box = section.getBoundingClientRect();
    const progress = Math.min(1, Math.max(0, -box.top / (box.height - innerHeight)));
    position += (progress * units - position) * EASING;
    draw(position, now);
  };
  new ResizeObserver(resize).observe(section.firstElementChild);
  document.fonts.ready.then(resize);
  resize();
  new IntersectionObserver(([entry]) => {
    cancelAnimationFrame(frame);
    if (entry.isIntersecting) frame = requestAnimationFrame(loop);
    else leave();
  }).observe(section);
};
