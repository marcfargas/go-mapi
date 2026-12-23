/**
 * Light / dark appearance.
 *
 * The preference ("system" | "light" | "dark") is persisted by Go in
 * settings.json. This module resolves it to the appearance in use, publishes
 * that as `data-theme` on <html> for the tokens in styles.css, keeps the
 * native titlebar and window background in step, and follows the system
 * appearance live while the preference is "system".
 */

import {
  WindowSetBackgroundColour,
  WindowSetDarkTheme,
  WindowSetLightTheme,
  WindowSetSystemDefaultTheme,
} from '../../wailsjs/runtime/runtime';
import { GetSettings, SetTheme } from '../../wailsjs/go/main/App';

export type ThemePreference = 'system' | 'light' | 'dark';
export type Appearance = 'light' | 'dark';

/** The --c-surface token of each appearance (styles.css), as RGB. */
const SURFACE: Record<Appearance, [number, number, number]> = {
  light: [0xff, 0xff, 0xff],
  dark: [0x1f, 0x1f, 0x1f],
};

let preference: ThemePreference = 'system';
let systemDark: MediaQueryList | null = null;

/** Absent or unknown values mean "follow the system". */
export function normalizeTheme(raw: unknown): ThemePreference {
  return raw === 'light' || raw === 'dark' ? raw : 'system';
}

function resolve(pref: ThemePreference): Appearance {
  if (pref !== 'system') return pref;
  return systemDark?.matches ? 'dark' : 'light';
}

/** Apply a preference to the page and the native window, and keep following it. */
export function applyTheme(pref: ThemePreference): Appearance {
  if (!systemDark && typeof window.matchMedia === 'function') {
    systemDark = window.matchMedia('(prefers-color-scheme: dark)');
    systemDark.addEventListener('change', () => {
      if (preference === 'system') applyTheme('system');
    });
  }
  preference = pref;
  const appearance = resolve(pref);
  document.documentElement.dataset.theme = appearance;
  try {
    if (pref === 'system') WindowSetSystemDefaultTheme();
    else if (pref === 'dark') WindowSetDarkTheme();
    else WindowSetLightTheme();
    WindowSetBackgroundColour(...SURFACE[appearance], 255);
  } catch {
    // No Wails runtime (browser preview): the page theme still applies.
  }
  return appearance;
}

/** The preference last applied: the saved one once initTheme has run. */
export function currentTheme(): ThemePreference {
  return preference;
}

/** Read the saved preference and apply it; used once, before the app mounts. */
export async function initTheme(): Promise<void> {
  let saved: unknown;
  try {
    saved = (await GetSettings()).theme;
  } catch {
    saved = undefined;
  }
  applyTheme(normalizeTheme(saved));
}

/** Persist the preference in settings.json. */
export async function saveTheme(pref: ThemePreference): Promise<void> {
  await SetTheme(pref);
}
