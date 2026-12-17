// Runs synchronously before first paint so the stored theme never flashes.
(function () {
  try {
    var pref = localStorage.getItem('yn_theme') || 'system';
    var dark = window.matchMedia && window.matchMedia('(prefers-color-scheme: dark)').matches;
    var theme = pref === 'system' ? (dark ? 'dark' : 'light') : pref;
    if (theme !== 'dark' && theme !== 'light') theme = 'light';
    document.documentElement.dataset.theme = theme;
    document.documentElement.style.colorScheme = theme;
  } catch (e) {
    document.documentElement.dataset.theme = 'light';
  }
})();
