import { test, expect } from './fixtures/user-component';

test('Send To guidance opens by keyboard, closes, and remains available', async ({ app }) => {
  const summary = app.page.getByText('Email with Send To');
  const details = app.page.locator('details.email-guidance');
  await expect(summary).toBeVisible();
  await expect(details).not.toHaveAttribute('open');
  await summary.focus();
  await app.page.keyboard.press('Enter');
  await expect(details).toHaveAttribute('open');
  await expect(details).toContainText('Send to → Mail recipient');
  await expect(details).toContainText('to create a Gmail draft');
  await expect(details).toContainText('Drafts are never sent automatically');
  await expect(details).toContainText('does not hijack mailto: links');
  await expect(app.page.getByRole('button', { name: 'Open Default Apps' })).toHaveCount(0);
  await app.page.keyboard.press('Enter');
  await expect(details).not.toHaveAttribute('open');
  await app.page.keyboard.press('Enter');
  await expect(details).toHaveAttribute('open');
});
