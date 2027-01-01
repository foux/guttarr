import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { api } from '../lib/api';
import { FileManagementSettingsView } from './FileManagementSettingsView';

describe('FileManagementSettingsView', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('inserts clicked token at the current cursor position', async () => {
    vi.spyOn(globalThis, 'fetch').mockResolvedValue(
      new Response(
        JSON.stringify({
          series_folder_template: '{Series Title} ()',
          file_naming_template: '{Series Title} - .{Ext}',
          use_hardlinks: true,
          auto_convert_mode: 'cbr_to_cbz',
          embed_comicinfo: true,
          auto_sync_comicinfo: true,
          recycle_bin_path: '',
          recycle_bin_cleanup_days: 7,
          updated_at: '2026-12-27T00:00:00Z',
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } },
      ),
    );

    render(<FileManagementSettingsView isAdmin={true} />);

    const folderInput = (await screen.findByLabelText('Series folder template')) as HTMLInputElement;
    // Place cursor inside "()" at index 16.
    folderInput.focus();
    folderInput.setSelectionRange(16, 16);

    const yearButtons = screen.getAllByRole('button', { name: '{Year}' });
    fireEvent.click(yearButtons[0]);

    await waitFor(() => {
      expect(folderInput.value).toBe('{Series Title} ({Year})');
    });
  });

  it('configures Recycle Bin folder and retention days, displays stats, and empties on click', async () => {
    vi.spyOn(api, 'getFileSettings').mockResolvedValue({
      series_folder_template: '{Series Title}',
      file_naming_template: '{Series Title} #{Issue:000}.{Ext}',
      oneshot_naming_template: '{Series Title} ({Year}).{Ext}',
      use_hardlinks: true,
      auto_convert_mode: 'cbr_to_cbz',
      embed_comicinfo: true,
      auto_sync_comicinfo: true,
      embed_comicinfo_pages: false,
      recycle_bin_path: '/datas/medias/.guttarr-recycle',
      recycle_bin_cleanup_days: 7,
      updated_at: '2026-12-31T00:00:00Z',
    });
    const statsSpy = vi
      .spyOn(api, 'getRecycleBinStats')
      .mockResolvedValueOnce({
        enabled: true,
        path: '/datas/medias/.guttarr-recycle',
        cleanup_days: 7,
        file_count: 2,
        total_bytes: 2 * 1024 * 1024,
      })
      .mockResolvedValueOnce({
        enabled: true,
        path: '/datas/medias/.guttarr-recycle',
        cleanup_days: 14,
        file_count: 2,
        total_bytes: 2 * 1024 * 1024,
      })
      .mockResolvedValue({
        enabled: true,
        path: '/datas/medias/.guttarr-recycle',
        cleanup_days: 14,
        file_count: 0,
        total_bytes: 0,
      });
    const updateSpy = vi.spyOn(api, 'updateFileSettings').mockResolvedValue({
      series_folder_template: '{Series Title}',
      file_naming_template: '{Series Title} #{Issue:000}.{Ext}',
      oneshot_naming_template: '{Series Title} ({Year}).{Ext}',
      use_hardlinks: true,
      auto_convert_mode: 'cbr_to_cbz',
      embed_comicinfo: true,
      auto_sync_comicinfo: true,
      embed_comicinfo_pages: false,
      recycle_bin_path: '/datas/medias/.guttarr-recycle',
      recycle_bin_cleanup_days: 14,
      updated_at: '2026-12-31T00:01:00Z',
    });
    const emptySpy = vi.spyOn(api, 'emptyRecycleBin').mockResolvedValue({
      removed_files: 2,
      freed_bytes: 2 * 1024 * 1024,
    });

    render(<FileManagementSettingsView isAdmin={true} />);

    expect(await screen.findByText(/2 file\(s\)/)).toBeInTheDocument();
    expect(statsSpy).toHaveBeenCalled();

    fireEvent.click(screen.getByRole('button', { name: '14 days' }));
    fireEvent.click(screen.getByRole('button', { name: 'Save File Management Settings' }));

    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          recycle_bin_path: '/datas/medias/.guttarr-recycle',
          recycle_bin_cleanup_days: 14,
        }),
      );
    });

    fireEvent.click(screen.getByRole('button', { name: 'Empty Recycle Bin Now' }));
    await waitFor(() => {
      expect(emptySpy).toHaveBeenCalled();
    });
    expect(await screen.findByText(/Emptied Recycle Bin \(2 file\(s\) freed/)).toBeInTheDocument();
  });

  it('filters naming tokens per active field and rejects blank Recycle Bin path when enabled', async () => {
    vi.spyOn(api, 'getFileSettings').mockResolvedValue({
      series_folder_template: '{Series Title}',
      file_naming_template: '{Series Title} - T{Issue:00}.{Ext}',
      oneshot_naming_template: '{Series Title} ({Year}).{Ext}',
      use_hardlinks: true,
      auto_convert_mode: 'cbr_to_cbz',
      embed_comicinfo: true,
      auto_sync_comicinfo: true,
      embed_comicinfo_pages: false,
      recycle_bin_path: '',
      recycle_bin_cleanup_days: 7,
      updated_at: '2026-12-31T00:00:00Z',
    });
    const updateSpy = vi.spyOn(api, 'updateFileSettings');

    render(<FileManagementSettingsView isAdmin={true} />);

    await screen.findByLabelText('Series folder template');
    // Series folder field hides issue-only tokens like {Ext} and T{Issue:00}.
    expect(screen.queryByRole('button', { name: '{Ext}' })).not.toBeInTheDocument();
    expect(screen.queryByRole('button', { name: 'T{Issue:00}' })).not.toBeInTheDocument();

    // Focusing Issue file naming template reveals issue tokens.
    fireEvent.focus(screen.getByLabelText('Issue file naming template'));
    expect(screen.getByRole('button', { name: '{Ext}' })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'T{Issue:00}' })).toBeInTheDocument();

    // Enabling Recycle Bin without entering a folder path blocks submission.
    fireEvent.click(screen.getByLabelText('Enable Recycle Bin'));
    fireEvent.click(screen.getByRole('button', { name: 'Save File Management Settings' }));

    expect(
      await screen.findByText(/Enter a Recycle Bin folder path before enabling/i),
    ).toBeInTheDocument();
    expect(updateSpy).not.toHaveBeenCalled();
  });

  it('preserves configured Recycle Bin folder path across disable, save, and re-enable', async () => {
    vi.spyOn(api, 'getFileSettings').mockResolvedValue({
      series_folder_template: '{Series Title}',
      file_naming_template: '{Series Title} - T{Issue:00}.{Ext}',
      oneshot_naming_template: '{Series Title} ({Year}).{Ext}',
      use_hardlinks: true,
      auto_convert_mode: 'cbr_to_cbz',
      embed_comicinfo: true,
      auto_sync_comicinfo: true,
      embed_comicinfo_pages: false,
      recycle_bin_enabled: true,
      recycle_bin_path: '/datas/medias/.guttarr-recycle',
      recycle_bin_cleanup_days: 7,
      updated_at: '2027-01-01T00:00:00Z',
    });
    vi.spyOn(api, 'getRecycleBinStats').mockResolvedValue({
      enabled: true,
      path: '/datas/medias/.guttarr-recycle',
      cleanup_days: 7,
      file_count: 0,
      total_bytes: 0,
    });
    const updateSpy = vi.spyOn(api, 'updateFileSettings').mockResolvedValue({
      series_folder_template: '{Series Title}',
      file_naming_template: '{Series Title} - T{Issue:00}.{Ext}',
      oneshot_naming_template: '{Series Title} ({Year}).{Ext}',
      use_hardlinks: true,
      auto_convert_mode: 'cbr_to_cbz',
      embed_comicinfo: true,
      auto_sync_comicinfo: true,
      embed_comicinfo_pages: false,
      recycle_bin_enabled: false,
      recycle_bin_path: '/datas/medias/.guttarr-recycle',
      recycle_bin_cleanup_days: 7,
      updated_at: '2027-01-01T00:01:00Z',
    });

    render(<FileManagementSettingsView isAdmin={true} />);

    const toggle = (await screen.findByLabelText('Enable Recycle Bin')) as HTMLInputElement;
    expect(toggle.checked).toBe(true);
    expect(screen.getByLabelText('Recycle Bin Folder')).toHaveValue(
      '/datas/medias/.guttarr-recycle',
    );

    // Disable and save -> sends recycle_bin_enabled: false while keeping recycle_bin_path intact.
    fireEvent.click(toggle);
    fireEvent.click(screen.getByRole('button', { name: 'Save File Management Settings' }));

    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledWith(
        expect.objectContaining({
          recycle_bin_enabled: false,
          recycle_bin_path: '/datas/medias/.guttarr-recycle',
        }),
      );
    });
    expect(await screen.findByText(/preserved while disabled/i)).toBeInTheDocument();

    // Re-enabling immediately restores the saved Recycle Bin folder input value.
    fireEvent.click(screen.getByLabelText('Enable Recycle Bin'));
    expect(screen.getByLabelText('Recycle Bin Folder')).toHaveValue(
      '/datas/medias/.guttarr-recycle',
    );
  });
});
