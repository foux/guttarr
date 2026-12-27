import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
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
});
