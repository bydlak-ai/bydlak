export interface Skill {
  name: string;
  description: string;
  scope: "global" | "local";
  manualOnly?: boolean;
}

export async function fetchSkills(signal?: AbortSignal): Promise<Skill[]> {
  const res = await fetch("/api/skills", { signal });
  if (!res.ok) throw new Error(`skills: ${res.status}`);
  const body = (await res.json()) as { skills?: Skill[] } | null;
  if (!Array.isArray(body?.skills)) throw new Error("Invalid skills response");
  return body.skills;
}
