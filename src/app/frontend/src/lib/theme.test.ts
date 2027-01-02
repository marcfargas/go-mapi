import { describe, it, expect, vi, beforeEach } from 'vitest';
import { readFileSync } from 'node:fs';

vi.mock('../../wailsjs/runtime/runtime', () => ({
  WindowSetBackgroundColour: vi.fn(),
  WindowSetDarkTheme: vi.fn(),
  WindowSetLightTheme: vi.fn(),
  WindowSetSystemDefaultTheme: vi.fn(),
}));
vi.mock('../../wailsjs/go/main/App', () => ({
  GetSettings: vi.fn(),
  SetTheme: vi.fn().mockResolvedValue(undefined),
}));

import {
  WindowSetBackgroundColour,
  WindowSetDarkTheme,
  WindowSetLightTheme,
  WindowSetSystemDefaultTheme,
} from '../../wailsjs/runtime/runtime';
import { GetSettings, SetTheme } from '../../wailsjs/go/main/App';
import { applyTheme, currentTheme, initTheme, normalizeTheme, saveTheme } from './theme';

// One system-appearance query for the whole file: theme.ts subscribes once.
const system = { matches: false, listeners: [] as Array<() => void> };
window.matchMedia = vi.fn(() => ({
  get matches() { return system.matches; },
  addEventListener: (_: string, cb: () => void) => { system.listeners.push(cb); },
})) as unknown as typeof window.matchMedia;

function setSystemDark(dark: boolean) {
  system.matches = dark;
  system.listeners.forEach((cb) => cb());
}

const activeTheme = () => document.documentElement.dataset.theme;

beforeEach(() => {
  system.matches = false;
});

describe('normalizeTheme', () => {
  it.each([
    ['light', 'light'], ['dark', 'dark'], ['system', 'system'],
    ['', 'system'], [undefined, 'system'], ['sepia', 'system'],
  ])('%s → %s', (raw, want) => {
    expect(normalizeTheme(raw)).toBe(want);
  });
});

describe('applyTheme', () => {
  it('applies a dark override to the page, titlebar and window background', () => {
    expect(applyTheme('dark')).toBe('dark');
    expect(activeTheme()).toBe('dark');
    expect(WindowSetDarkTheme).toHaveBeenCalledTimes(1);
    expect(WindowSetBackgroundColour).toHaveBeenLastCalledWith(0x0e, 0x15, 0x24, 255);
  });

  it('applies a light override even when the system is dark', () => {
    system.matches = true;
    expect(applyTheme('light')).toBe('light');
    expect(activeTheme()).toBe('light');
    expect(WindowSetLightTheme).toHaveBeenCalledTimes(1);
    expect(WindowSetBackgroundColour).toHaveBeenLastCalledWith(0xfa, 0xf9, 0xf7, 255);
  });

  it('follows the system appearance, including live changes', () => {
    applyTheme('system');
    expect(activeTheme()).toBe('light');
    expect(WindowSetSystemDefaultTheme).toHaveBeenCalledTimes(1);

    setSystemDark(true);
    expect(activeTheme()).toBe('dark');
    expect(WindowSetBackgroundColour).toHaveBeenLastCalledWith(0x0e, 0x15, 0x24, 255);

    setSystemDark(false);
    expect(activeTheme()).toBe('light');
    expect(WindowSetBackgroundColour).toHaveBeenLastCalledWith(0xfa, 0xf9, 0xf7, 255);
  });

  it('ignores system changes while an override is set', () => {
    applyTheme('light');
    setSystemDark(true);
    expect(activeTheme()).toBe('light');
    expect(WindowSetBackgroundColour).toHaveBeenCalledTimes(1);
  });

  it('still themes the page when the native window calls fail', () => {
    vi.mocked(WindowSetDarkTheme).mockImplementationOnce(() => { throw new Error('no runtime'); });
    expect(applyTheme('dark')).toBe('dark');
    expect(activeTheme()).toBe('dark');
  });
});

describe('initTheme / saveTheme', () => {
  it('applies the saved preference', async () => {
    vi.mocked(GetSettings).mockResolvedValueOnce({ mode: 'manual', theme: 'dark' } as never);
    await initTheme();
    expect(activeTheme()).toBe('dark');
    expect(currentTheme()).toBe('dark');
  });

  it('follows the system when no preference is saved or settings cannot be read', async () => {
    system.matches = true;
    vi.mocked(GetSettings).mockResolvedValueOnce({ mode: 'manual' } as never);
    await initTheme();
    expect(activeTheme()).toBe('dark');

    system.matches = false;
    vi.mocked(GetSettings).mockRejectedValueOnce(new Error('binding unavailable'));
    await initTheme();
    expect(activeTheme()).toBe('light');
  });

  it('persists the preference through the Go binding', async () => {
    await saveTheme('dark');
    expect(SetTheme).toHaveBeenCalledWith('dark');
  });
});

// The colour tokens are this change's configuration: every text/background
// pairing the views use must meet WCAG AA (4.5:1) in both appearances.
describe('theme tokens', () => {
  // Vitest runs from the frontend package root and stubs CSS imports.
  const css = readFileSync('src/lib/styles.css', 'utf8');
  const block = (selector: string): Record<string, string> => {
    const start = css.indexOf(`${selector} {`);
    expect(start, `${selector} block`).toBeGreaterThanOrEqual(0);
    const body = css.slice(start, css.indexOf('}', start));
    return Object.fromEntries([...body.matchAll(/(--c-[\w-]+):\s*(#[0-9a-fA-F]{6})/g)].map((m) => [m[1], m[2]]));
  };
  const light = block(':root');
  const tokens = { light, dark: { ...light, ...block(':root[data-theme="dark"]') } };

  const luminance = (hex: string) => {
    const [r, g, b] = [1, 3, 5].map((i) => {
      const c = parseInt(hex.slice(i, i + 2), 16) / 255;
      return c <= 0.03928 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
    });
    return 0.2126 * r + 0.7152 * g + 0.0722 * b;
  };
  const contrast = (a: string, b: string) => {
    const [hi, lo] = [luminance(a), luminance(b)].sort((x, y) => y - x);
    return (hi + 0.05) / (lo + 0.05);
  };

  const pairs: Array<[string, string]> = [
    ['--c-text', '--c-surface'],
    ['--c-text', '--c-surface-alt'],
    ['--c-text', '--c-elevated'],
    ['--c-text', '--c-tint'],
    ['--c-text-muted', '--c-surface'],
    ['--c-text-muted', '--c-surface-alt'],
    ['--c-text-muted', '--c-elevated'],
    ['--c-on-accent', '--c-accent'],
    ['--c-on-accent', '--c-accent-hover'],
    ['--c-accent', '--c-surface'],
    ['--c-accent', '--c-surface-alt'],
    ['--c-accent', '--c-tint'],
    ['--c-on-destructive', '--c-destructive'],
    ['--c-destructive', '--c-surface'],
    ['--c-destructive', '--c-surface-alt'],
    ['--c-destructive', '--c-elevated'],
    ['--c-success-text', '--c-surface-alt'],
    ['--c-warning-text', '--c-surface-alt'],
  ];

  describe.each(['light', 'dark'] as const)('%s', (appearance) => {
    it.each(pairs)('%s on %s meets 4.5:1', (fg, bg) => {
      const t = tokens[appearance];
      expect(t[fg], fg).toBeDefined();
      expect(t[bg], bg).toBeDefined();
      expect(contrast(t[fg], t[bg])).toBeGreaterThanOrEqual(4.5);
    });

    it.each(['--c-surface', '--c-surface-alt', '--c-elevated'])('control borders on %s meet 3:1', (surface) => {
      const palette = tokens[appearance];
      expect(contrast(palette['--c-control-border'], palette[surface])).toBeGreaterThanOrEqual(3);
    });
  });

  it('gives the dark appearance its own value for every colour token', () => {
    expect(Object.keys(block(':root[data-theme="dark"]')).sort()).toEqual(Object.keys(light).sort());
  });
});
