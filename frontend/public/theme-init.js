// Applies the saved colour theme before the app loads, so a light-mode page
// does not flash dark first. Kept in sync with src/composables/theme.ts.
(function () {
  var mode = 'system'
  try { mode = localStorage.getItem('omnicd-theme') || 'system' } catch (e) { /* storage blocked */ }
  var theme = mode
  if (theme !== 'light' && theme !== 'dark' && theme !== 'dim') {
    theme = window.matchMedia && window.matchMedia('(prefers-color-scheme: light)').matches ? 'light' : 'dark'
  }
  document.documentElement.setAttribute('data-theme', theme)
})()
