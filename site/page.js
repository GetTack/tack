// Boutons « Copier » : la feuille de style anime la coche à partir de .is-done.
{
  const DONE_MS = 1700;
  const status = document.querySelector('[data-copy-status]');
  document.querySelectorAll('[data-copy]').forEach((button) => {
    const label = button.querySelector('span');
    let timer;
    button.addEventListener('click', async () => {
      clearTimeout(timer);
      status.textContent = '';
      try {
        await navigator.clipboard.writeText(button.dataset.copy);
        button.classList.add('is-done');
        status.textContent = 'Copié';
      } catch {
        label.textContent = 'Échec';
        status.textContent = 'La copie a échoué';
      }
      timer = setTimeout(() => {
        button.classList.remove('is-done');
        label.textContent = 'Copier';
      }, DONE_MS);
    });
  });
}
