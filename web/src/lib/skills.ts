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
  if (!Array.isArray(body?.skills) || body.skills.some(skill =>
    !skill || typeof skill.name !== "string" || typeof skill.description !== "string" ||
    (skill.scope !== "global" && skill.scope !== "local")
  )) throw new Error("Invalid skills response");
  return body.skills;
}

/** The fact line under "Skills": how many, and where they come from. */
export function skillFacts(skills: Skill[]): string {
  const local = skills.filter(skill => skill.scope === "local").length;
  const facts = [`${skills.length} ${skills.length === 1 ? "skill" : "skills"}`];
  if (skills.length - local) facts.push(`${skills.length - local} global`);
  if (local) facts.push(`${local} in this repo`);
  return facts.join(" · ");
}

export const skillKey =(skill: Skill) => `${skill.scope}:${skill.name}`;

export function filterSkills(skills: Skill[], query: string, scope: Skill["scope"] | "all"): Skill[] {
  const term = query.trim().toLowerCase();
  return skills.filter(skill => (scope === "all" || skill.scope === scope) &&
    (skill.name.toLowerCase().includes(term) || skill.description.toLowerCase().includes(term)));
}

function sentences(description: string): string[] {
  return description.trim().split(/(?<=[.!?])\s+(?=[A-Z])/).filter(Boolean);
}

export function skillSummary(skill: Skill): string {
  return sentences(skill.description)[0] ?? "";
}

export function describeSkill(skill: Skill, catalog: Skill[]) {
  const [summary = "", ...rest] = sentences(skill.description);
  const sections = ["Use it when", "Not for", "Limits", "Reach for another skill"]
    .map(label => ({ label, text: [] as string[] }));
  const mentions = (text: string) => new Set(text.match(/[\w-]+/g));
  const names = mentions(skill.description);
  const related = catalog.filter(other => other.name !== skill.name && names.has(other.name));
  for (const sentence of rest) {
    const [use, excluded] = sentence.split(/\s+—\s+(?=not for )/i, 2);
    if (excluded) {
      sections[0].text.push(use);
      sections[1].text.push(excluded);
    } else {
      const words = mentions(sentence);
      const index = /^not for\b/i.test(sentence) ? 1
        : related.some(other => words.has(other.name)) ? 3
        : /^use\b/i.test(sentence) ? 0 : 2;
      sections[index].text.push(sentence);
    }
  }
  return { summary, sections: sections.filter(section => section.text.length), related };
}
