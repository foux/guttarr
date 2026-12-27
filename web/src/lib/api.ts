export interface User {
  id: string;
  username: string;
  display_name: string;
  email: string;
  role: 'admin' | 'user';
  oidc_issuer?: string;
  created_at: string;
}

export interface AuthStatus {
  needs_setup: boolean;
  authenticated: boolean;
  user?: User;
  current_session_id?: string;
  oidc_enabled: boolean;
  oidc_display_name: string;
  oidc_redirect_uri: string;
}

export interface SessionInfo {
  id: string;
  user_id: string;
  auth_method: 'local' | 'oidc';
  user_agent: string;
  ip_address: string;
  expires_at: string;
  created_at: string;
}

export interface APIKeyInfo {
  id: string;
  name: string;
  key_prefix: string;
  user_id: string;
  last_used_at?: string;
  created_at: string;
}

export interface OIDCConfig {
  enabled: boolean;
  display_name: string;
  issuer_url: string;
  client_id: string;
  client_secret?: string;
  has_secret: boolean;
  scopes: string;
  admin_group: string;
  auto_register: boolean;
}

export interface RootFolder {
  id: string;
  name: string;
  path: string;
  media_type: 'bd' | 'comic' | 'manga' | 'mixed';
  default_metadata_provider: string;
  default_naming_template: string;
  accessible: boolean;
  free_space_bytes: number;
  created_at: string;
  updated_at: string;
}

async function request<T>(url: string, init?: RequestInit): Promise<T> {
  const res = await fetch(url, {
    credentials: 'same-origin',
    headers: {
      'Content-Type': 'application/json',
      ...(init?.headers ?? {}),
    },
    ...init,
  });

  if (!res.ok) {
    let message = `HTTP ${res.status}`;
    try {
      const body = (await res.json()) as { detail?: string; title?: string };
      message = body.detail || body.title || message;
    } catch {
      // Ignore non-JSON error responses.
    }
    throw new Error(message);
  }

  if (res.status === 204) {
    return undefined as T;
  }

  return (await res.json()) as T;
}

export const api = {
  getAuthStatus: () => request<AuthStatus>('/api/v1/auth/status'),
  setupAdmin: (username: string, password: string) =>
    request<{ user: User }>('/api/v1/auth/setup', {
      method: 'POST',
      body: JSON.stringify({ username, password }),
    }),
  login: (username: string, password: string, remember_me: boolean) =>
    request<{ user: User }>('/api/v1/auth/login', {
      method: 'POST',
      body: JSON.stringify({ username, password, remember_me }),
    }),
  logout: () => request<{ ok: boolean }>('/api/v1/auth/logout', { method: 'POST' }),
  listSessions: () =>
    request<{ current_session_id?: string; sessions: SessionInfo[] }>('/api/v1/auth/sessions'),
  revokeSession: (id: string) =>
    request<void>(`/api/v1/auth/sessions/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  listAPIKeys: () => request<{ keys: APIKeyInfo[] }>('/api/v1/auth/api-keys'),
  createAPIKey: (name: string) =>
    request<{ key: APIKeyInfo; raw_key: string }>('/api/v1/auth/api-keys', {
      method: 'POST',
      body: JSON.stringify({ name }),
    }),
  deleteAPIKey: (id: string) =>
    request<void>(`/api/v1/auth/api-keys/${encodeURIComponent(id)}`, { method: 'DELETE' }),
  getOIDCConfig: () =>
    request<{ config: OIDCConfig; redirect_uri: string }>('/api/v1/auth/oidc/config'),
  updateOIDCConfig: (cfg: Omit<OIDCConfig, 'has_secret'>) =>
    request<{ config: OIDCConfig; redirect_uri: string }>('/api/v1/auth/oidc/config', {
      method: 'PUT',
      body: JSON.stringify(cfg),
    }),
  testOIDC: (issuer_url: string) =>
    request<{ issuer: string; authorization_endpoint: string; token_endpoint: string }>(
      '/api/v1/auth/oidc/test',
      {
        method: 'POST',
        body: JSON.stringify({ issuer_url }),
      },
    ),
  listRootFolders: () => request<{ root_folders: RootFolder[] }>('/api/v1/root-folders'),
  createRootFolder: (payload: {
    name: string;
    path: string;
    media_type: RootFolder['media_type'];
    default_metadata_provider: string;
    default_naming_template: string;
  }) =>
    request<RootFolder>('/api/v1/root-folders', {
      method: 'POST',
      body: JSON.stringify(payload),
    }),
  deleteRootFolder: (id: string) =>
    request<void>(`/api/v1/root-folders/${encodeURIComponent(id)}`, { method: 'DELETE' }),
};

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB', 'PB'];
  const exp = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  const val = bytes / 1024 ** exp;
  return `${val.toFixed(val >= 100 ? 0 : 1)} ${units[exp]}`;
}
