import { mount } from 'svelte';
import App from './App.svelte';
import { initTheme } from './lib/theme';

// Resolve the theme before the first paint of the app, so a saved light or
// dark override never shows the other appearance first.
void initTheme().then(() => {
  mount(App, {
    target: document.getElementById('app')!,
  });
});
