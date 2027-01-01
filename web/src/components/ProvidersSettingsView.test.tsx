import { fireEvent, render, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { api, type MetadataProviderConfig } from '../lib/api';
import { AddSeriesView } from './AddSeriesView';
import { ProvidersSettingsView } from './ProvidersSettingsView';

const sampleProviders: MetadataProviderConfig[] = [
  {
    id: 'bedetheque',
    display_name: 'Bedetheque',
    enabled: true,
    base_url: 'https://www.bedetheque.com',
    has_api_key: false,
    auth_type: 'none',
    requires_auth: false,
    rate_limit_rpm: 20,
    default_language_iso: 'fr',
    updated_at: '2026-12-30T00:00:00Z',
  },
  {
    id: 'comicvine',
    display_name: 'Comic Vine',
    enabled: false,
    base_url: 'https://comicvine.gamespot.com/api',
    has_api_key: false,
    auth_type: 'api_key',
    requires_auth: true,
    rate_limit_rpm: 3,
    default_language_iso: 'en',
    updated_at: '2026-12-30T00:00:00Z',
  },
  {
    id: 'metron',
    display_name: 'Metron',
    enabled: false,
    base_url: 'https://metron.cloud/api',
    username: '',
    has_api_key: false,
    auth_type: 'basic',
    requires_auth: true,
    rate_limit_rpm: 20,
    default_language_iso: 'en',
    updated_at: '2026-12-30T00:00:00Z',
  },
];

describe('ProvidersSettingsView & AddSeriesView enabled filtering', () => {
  afterEach(() => {
    vi.restoreAllMocks();
  });

  it('renders auth fields by auth_type and saves username + enabled state', async () => {
    vi.spyOn(api, 'listProviders').mockResolvedValue({ providers: sampleProviders });
    const updateSpy = vi.spyOn(api, 'updateProvider').mockResolvedValue({
      ...sampleProviders[2],
      enabled: true,
      username: 'alice',
      has_api_key: true,
    });

    render(<ProvidersSettingsView isAdmin={true} />);

    expect(await screen.findByText('Bedetheque')).toBeInTheDocument();
    expect(screen.getByText('No credentials')).toBeInTheDocument();

    // Opening Comic Vine modal exposes API key field.
    fireEvent.click(screen.getByRole('button', { name: 'Configure Comic Vine' }));
    expect(screen.getByLabelText('Comic Vine API key')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'Cancel' }));

    // Enabling Metron without stored credentials opens its Configure modal directly with basic auth fields.
    fireEvent.click(screen.getByLabelText('Enable Metron'));
    expect(screen.getByLabelText('Metron username')).toBeInTheDocument();
    expect(screen.getByLabelText('Metron password')).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText('Metron username'), { target: { value: 'alice' } });
    fireEvent.change(screen.getByLabelText('Metron password'), { target: { value: 's3cret' } });
    fireEvent.click(screen.getByRole('button', { name: 'Save' }));

    await waitFor(() => {
      expect(updateSpy).toHaveBeenCalledWith(
        'metron',
        expect.objectContaining({
          enabled: true,
          username: 'alice',
          api_key: 's3cret',
        }),
      );
    });
  });

  it('only lists enabled providers in AddSeriesView selector', async () => {
    vi.spyOn(api, 'listRootFolders').mockResolvedValue({ root_folders: [] });
    vi.spyOn(api, 'getFileSettings').mockResolvedValue({
      series_folder_template: '{Series Title}',
      default_naming_template: '{Series Title} - T{Issue:00}.{Ext}',
      convert_cbr_to_cbz: true,
      convert_pdf_to_cbz: true,
      embed_comicinfo_on_import: true,
    } as never);
    vi.spyOn(api, 'listProviders').mockResolvedValue({ providers: sampleProviders });

    render(<AddSeriesView onAdded={() => {}} />);

    const select = await screen.findByLabelText('Metadata provider');
    await waitFor(() => {
      const options = Array.from(select.querySelectorAll('option')).map((o) => o.textContent);
      expect(options).toEqual(['All Enabled Providers', 'Bedetheque']);
    });
  });
});
