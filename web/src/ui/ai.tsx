// SPDX-License-Identifier: AGPL-3.0-or-later
// The AI stack is fixed (design notes "Simple AI configuration"): Desert Ant Voz,
// Ear and Who for transcripts, language and speakers; Anthropic for chapters
// and sponsor reads. These are the shapes of /api/admin/ai and /api/ai.
export interface AiUsage { provider: string; role: string; calls: number; units: number; cost_micros: number; estimated?: boolean }
/** One Anthropic task's model: a pinned ID or a family's newest ("latest:sonnet"). */
export interface AiTaskModel { choice: string; latest: boolean; family?: string; model: string; name: string; label: string; since?: number; price_estimated: boolean; warning?: string }
export interface AiFamilyModel { model: string; name: string; display_name?: string; since?: number; candidate?: string; canary_error?: string; canary_at?: number; price_estimated: boolean }
export interface AiKnownModel { id: string; display_name: string; family?: string; created_at: number; lifecycle?: string }
export interface AiModelSwitch { at: number; family: string; from: string; to: string; error?: string }
export interface AiModels {
  tasks: Record<string, AiTaskModel>; families: Record<string, AiFamilyModel>; available: AiKnownModel[]; history: AiModelSwitch[];
  checked_at?: number; attempted_at?: number; error?: string;
}
export interface EdgeEngineRule { job: string; engine: string; version: string; status: 'accepted' | 'suspended' | 'off'; checks: number; fails: number; accepted: number; note?: string }
export interface AiJob { id: string; name: string; runs: string; via: string; detail: string; provider: string; model: string; spent_micros: number; failures: number }
/** A speech worker (Voz, Parakeet) as the server's last health probe saw it. */
export interface SpeechWorker { name: string; url_host?: string; status: 'online' | 'busy' | 'offline' | 'off'; checked_at?: number; since?: number; error?: string }
import { t } from '../i18n';
import { date } from '../i18n/fmt';
const hhmm = (ms: number) => date(ms, { hour: '2-digit', minute: '2-digit' });
/** A worker's state in words. Offline is muted, not an error: jobs wait for it and devices may step in. */
export const workerLine = (w: SpeechWorker) =>
  w.status === 'online' ? t('admin.worker.online') : w.status === 'busy' ? t('admin.worker.busy') : w.status === 'off' ? t('admin.worker.off')
    : w.since ? t('admin.worker.offlineSince', { time: hhmm(w.since) }) : t('admin.worker.offline');
export interface AiState {
  jobs: AiJob[]; usage: AiUsage[]; workers?: SpeechWorker[]; models?: AiModels;
  /** Server transcripts without speaker labels, and why (most common reason first). */
  speakers?: { unlabelled: number; reasons?: { reason: string; count: number }[] };
  month?: { spent_micros: number; projected_micros: number; limit_micros: number; prefetch: boolean };
  audio_hours_month?: number; ai_hours_month?: number; batch?: boolean; provider_limits?: Record<string, number> | null; failures?: Record<string, number>;
  edge?: { enabled: boolean; jobs_month: number; transcripts_month: number; devices: number; users: number; deadline_minutes: number; always_deadline_minutes: number; engines: EdgeEngineRule[] };
  keys: {
    anthropic: { has_key: boolean; last4?: string; updated_at?: number; limit_micros?: number };
    desertant: { voz_up?: boolean; server_key?: boolean; key_last4?: string; licence_reachable?: boolean; fallback_up?: boolean };
  };
}
export interface AiTest { ok: boolean; detail: string; models?: string[] }

/** The logo squares of the two services (design canvas AdminAI). */
export const LOOK: Record<string, { ini: string; bg: string; fg: string; name: string }> = {
  desertant: { ini: 'DA', bg: '#C8752B', fg: '#FFFFFF', name: 'Desert Ant' },
  anthropic: { ini: 'A', bg: '#D97757', fg: '#FFFFFF', name: 'Anthropic' },
};

/** Monthly cost at 26 hours of audio that get AI (the comparison of 19 Dec 2026); the page scales it. */
export const COST_26H: Record<string, { cost: number; batch?: number }> = {
  chapters: { cost: 0.83, batch: 0.34 },
  sponsors: { cost: 0.07 },
};
