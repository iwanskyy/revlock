// Public-key traffic has its own allocation; projects.bytes is for owner uploads.
export const RECORDING_QUOTA = 25 * (1 << 20);
export const TOTAL_RECORDING_QUOTA = 500 * (1 << 20);

// Created by the application before use, including on databases from older versions.
export const recordingSchema = `CREATE TABLE IF NOT EXISTS recording_usage (
  project_id TEXT PRIMARY KEY, bytes INTEGER NOT NULL DEFAULT 0 CHECK(bytes>=0)
)`;
export const recordingBytes = `(SELECT coalesce(sum(r.bytes),0) FROM recording_usage r JOIN projects p ON p.id=r.project_id)`;
export const hostedBytes = `(coalesce((SELECT sum(bytes) FROM projects),0)+${recordingBytes})`;
