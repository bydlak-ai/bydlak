export interface CheckEvidence {
  status: "passed" | "failed" | "blocked" | "not checked";
  tree?: string;
  command?: string[];
  reason?: string;
}

export async function fetchCheckEvidence(signal: AbortSignal): Promise<CheckEvidence> {
  const res = await fetch("/api/evidence", { cache: "no-store", signal });
  if (!res.ok) throw new Error(`evidence: ${res.status}`);
  return (await res.json()) as CheckEvidence;
}
