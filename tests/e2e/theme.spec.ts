import { test, expect } from './fixtures/user-component';

test('follows the system appearance live; a saved override wins and survives reload', async ({ app }) => {
  let theme: string | undefined;
  const saved: string[] = [];
  const settings = () => ({
    mode: 'manual', autostart_enabled: true, default_apps_prompted: true, update_checks_enabled: true,
    ...(theme ? { theme } : {}),
  });
  await app.page.route('**/__e2e/call', async (route) => {
    const { method, args } = route.request().postDataJSON() as { method: string; args?: unknown[] };
    if (method === 'GetSettings') return route.fulfill({ json: settings() });
    if (method === 'GetSettingsState') return route.fulfill({ json: { settings: settings() } });
    if (method === 'SetTheme') {
      theme = String(args?.[0]);
      saved.push(theme);
      return route.fulfill({ json: null });
    }
    return route.continue();
  });

  const html = app.page.locator('html');
  const manual = app.page.getByRole('button', { name: 'Manual' });
  const preferences = app.page.getByRole('button', { name: 'Preferences' });
  const select = app.page.getByRole('combobox', { name: 'Theme' });

  await app.page.emulateMedia({ colorScheme: 'light' });
  await app.page.reload();
  await expect(html).toHaveAttribute('data-theme', 'light');
  await expect(html).toHaveCSS('background-color', 'rgb(250, 249, 247)');
  await expect(app.page.locator('body')).toHaveCSS('color', 'rgb(22, 34, 61)');
  await expect(manual).toHaveCSS('background-color', 'rgb(58, 92, 235)');
  await expect(manual).toHaveCSS('color', 'rgb(255, 255, 255)');

  // The system switches to dark while the app is open.
  await app.page.emulateMedia({ colorScheme: 'dark' });
  await expect(html).toHaveAttribute('data-theme', 'dark');
  await expect(html).toHaveCSS('background-color', 'rgb(14, 21, 36)');
  await expect(app.page.locator('body')).toHaveCSS('color', 'rgb(243, 242, 238)');
  await expect(manual).toHaveCSS('background-color', 'rgb(163, 183, 255)');
  await expect(manual).toHaveCSS('color', 'rgb(14, 21, 36)');

  await preferences.click();
  await expect(select).toHaveValue('system');
  await select.selectOption('light');
  await expect(html).toHaveAttribute('data-theme', 'light');
  await expect.poll(() => saved).toEqual(['light']);

  // The override holds against the dark system, also after a restart.
  await app.page.reload();
  await expect(html).toHaveAttribute('data-theme', 'light');
  await preferences.click();
  await expect(select).toHaveValue('light');

  await select.selectOption('system');
  await expect(html).toHaveAttribute('data-theme', 'dark');
  await expect.poll(() => saved).toEqual(['light', 'system']);
});
