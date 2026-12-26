import { describe, expect, it, vi } from 'vitest';
import { fireEvent, render } from '@testing-library/svelte';
import UpdatePanel from './UpdatePanel.svelte';
import type { UpdateState } from '../settings';

const { openUpdateAction, setUpdateChannelMock } = vi.hoisted(() => ({
  openUpdateAction: vi.fn(),
  setUpdateChannelMock: vi.fn().mockResolvedValue(undefined),
}));
vi.mock('../../../wailsjs/go/main/App', () => ({ OpenUpdateAction: openUpdateAction }));
vi.mock('../settings', () => ({
  checkForUpdatesNow: vi.fn(),
  setUpdateChannel: setUpdateChannelMock,
}));

function state(overrides: Partial<UpdateState> = {}): UpdateState {
  return {
    currentVersion: '4.0.0', latestVersion: '', latestReleaseUrl: '', installerUrl: '',
    updateAvailable: false, lastCheckedAt: '', enabled: true, ...overrides,
  } as UpdateState;
}

describe('UpdatePanel channel guidance', () => {
  it('does not claim up to date before a valid response', () => {
    const { getByRole, getByText } = render(UpdatePanel, { props: { update: state({ distributionChannel: 'standalone' }), onClose: vi.fn() } });
    expect(getByRole('heading', { name: 'Update status unavailable' })).toBeInTheDocument();
    expect(getByText('No verified update result is available yet.')).toBeInTheDocument();
  });

  it('uses the fixed Store action and never presents a standalone installer', async () => {
    openUpdateAction.mockClear();
    const update = state({ latestVersion: '4.0.1', updateAvailable: true, distributionChannel: 'store',
      updateActionUrl: 'ms-windows-store://downloadsandupdates', updateActionLabel: 'Open Microsoft Store updates' });
    const { getByRole, queryByText } = render(UpdatePanel, { props: { update, onClose: vi.fn() } });
    await fireEvent.click(getByRole('button', { name: 'Open Microsoft Store updates' }));
    expect(openUpdateAction).toHaveBeenCalledOnce();
    expect(queryByText(/download and run the installer/i)).toBeNull();
  });

  it('gives machine repair guidance without a self-install action', () => {
    const update = state({ distributionChannel: 'machine', updateGuidance: 'The machine installation needs repair. Contact your administrator.' });
    const { getByText, queryByRole } = render(UpdatePanel, { props: { update, onClose: vi.fn() } });
    expect(getByText(update.updateGuidance!)).toBeInTheDocument();
    expect(queryByRole('button', { name: /check for updates now/i })).toBeNull();
    expect(queryByRole('button', { name: /open download page/i })).toBeNull();
  });

  it('shows local installed health rather than server release compatibility', () => {
    const update = state({ compatibility: 'compatible', lastSuccessfulAt: '2026-09-25T00:00:00Z' });
    const { getByText, queryByText } = render(UpdatePanel, { props: { update, componentsHealthy: false, onClose: vi.fn() } });
    expect(getByText('Need attention — see the main window')).toBeInTheDocument();
    expect(queryByText('compatible')).toBeNull();
  });

  it('allows switching between stable and edge release channels on standalone installs', async () => {
    setUpdateChannelMock.mockClear();
    const update = state({ distributionChannel: 'standalone', updateChannel: 'stable' });
    const { getByLabelText } = render(UpdatePanel, { props: { update, onClose: vi.fn() } });
    const select = getByLabelText('Release channel') as HTMLSelectElement;
    expect(select.value).toBe('stable');
    await fireEvent.change(select, { target: { value: 'edge' } });
    expect(setUpdateChannelMock).toHaveBeenCalledWith('edge');
  });

  it('hides release channel selector for Store, machine-managed, and unknown installs', () => {
    const storeView = render(UpdatePanel, { props: { update: state({ distributionChannel: 'store' }), onClose: vi.fn() } });
    expect(storeView.queryByLabelText('Release channel')).toBeNull();
    const machineView = render(UpdatePanel, { props: { update: state({ distributionChannel: 'machine' }), onClose: vi.fn() } });
    expect(machineView.queryByLabelText('Release channel')).toBeNull();
    const unknownView = render(UpdatePanel, { props: { update: state({ distributionChannel: 'unknown' }), onClose: vi.fn() } });
    expect(unknownView.queryByLabelText('Release channel')).toBeNull();
  });

  it('shows Update now copy for direct MSI updates and guards against double-clicks while Updating', async () => {
    let resolveAction!: () => void;
    openUpdateAction.mockReset().mockImplementation(() => new Promise<void>((r) => { resolveAction = r; }));
    const update = state({
      latestVersion: '4.0.1',
      updateAvailable: true,
      distributionChannel: 'standalone',
      updateActionUrl: 'https://updates.lachispa.dev/marcfargas/go-mapi/desktop/go-mapi-4.0.1-x64.msi',
      updateActionLabel: 'Update now',
    });
    const { getByRole, getByText } = render(UpdatePanel, { props: { update, onClose: vi.fn() } });
    expect(getByText(/administrator approval/i)).toBeInTheDocument();

    const btn = getByRole('button', { name: 'Update now' }) as HTMLButtonElement;
    await fireEvent.click(btn);
    expect(openUpdateAction).toHaveBeenCalledOnce();

    const busyBtn = getByRole('button', { name: 'Updating…' }) as HTMLButtonElement;
    expect(busyBtn.disabled).toBe(true);
    await fireEvent.click(busyBtn);
    expect(openUpdateAction).toHaveBeenCalledOnce();

    resolveAction();
    await new Promise((r) => setTimeout(r, 0));
    expect(getByRole('button', { name: 'Update now' })).not.toBeDisabled();
  });

  it('disables the channel selector while a manual check is in flight', async () => {
    const { checkForUpdatesNow } = await import('../settings');
    let resolveCheck!: () => void;
    vi.mocked(checkForUpdatesNow).mockReset().mockImplementation(() => new Promise<void>((r) => { resolveCheck = r; }));
    const update = state({ distributionChannel: 'standalone', updateChannel: 'stable' });
    const { getByRole, getByLabelText } = render(UpdatePanel, { props: { update, onClose: vi.fn() } });

    await fireEvent.click(getByRole('button', { name: 'Check for updates now' }));
    expect(getByRole('button', { name: 'Checking…' })).toBeDisabled();
    expect((getByLabelText('Release channel') as HTMLSelectElement).disabled).toBe(true);

    resolveCheck();
    await new Promise((r) => setTimeout(r, 0));
    expect((getByLabelText('Release channel') as HTMLSelectElement).disabled).toBe(false);
  });
});

describe('UpdatePanel with update checks disabled by policy', () => {
  it('explains the policy and offers no check, channel or update control', () => {
    const update = state({
      distributionChannel: 'standalone', disabledByPolicy: true, enabled: false,
      updateGuidance: 'Update checks are turned off by your organization.',
    });
    const { getByText, queryByRole, queryByLabelText, queryByText } = render(UpdatePanel, { props: { update, onClose: vi.fn() } });
    expect(getByText('Update checks are turned off by your organization.')).toBeInTheDocument();
    expect(queryByRole('button', { name: /check for updates now/i })).toBeNull();
    expect(queryByLabelText('Release channel')).toBeNull();
    expect(queryByText(/enabled by default/i)).toBeNull();
  });
});
