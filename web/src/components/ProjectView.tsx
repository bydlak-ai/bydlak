import { useEffect, useState, type ComponentProps } from "react";
import { Activity, BookOpen, Search } from "lucide-react";
import { describeSkill, fetchSkills, filterSkills, skillFacts, skillKey, skillSummary, type Skill } from "@/lib/skills";
import { ActivityView } from "./ActivityView";
import "./projectView.css";

const PAGES = [
  { id: "activity", label: "Night watch", icon: Activity },
  { id: "skills", label: "Skills", icon: BookOpen },
] as const;
const SCOPES = [["all", "All"], ["global", "Global"], ["local", "This repo"]] as const;

type ProjectPage = (typeof PAGES)[number]["id"];
type Scope = (typeof SCOPES)[number][0];
type SkillActions = {
  onUseSkill?: (name: string) => void;
  mentionSkill?: { title: string; insert: (name: string) => void };
};

export function ProjectView({ onUseSkill, mentionSkill, active = true, ...activity }: ComponentProps<typeof ActivityView> & SkillActions) {
  const [page, setPage] = useState<ProjectPage>("activity");
  const [visitedSkills, setVisitedSkills] = useState(false);
  return (
    <div className="project-view">
      <nav className="project-nav" aria-label="Project">
        {PAGES.map(({ id, label, icon: Icon }) => (
          <button key={id} type="button" aria-current={page === id ? "page" : undefined} onClick={() => {
            setPage(id);
            if (id === "skills") setVisitedSkills(true);
          }}><Icon size={16} aria-hidden="true" />{label}</button>
        ))}
      </nav>
      <div hidden={page !== "activity"} className="project-scroll">
        <ActivityView {...activity} active={active && page === "activity"} />
      </div>
      {visitedSkills && <div hidden={page !== "skills"} className="project-scroll">
        <AvailableSkills onUseSkill={onUseSkill} mentionSkill={mentionSkill} />
      </div>}
    </div>
  );
}

function ScopeBadge({ skill }: { skill: Skill }) {
  return <span className="project-chip">{skill.scope === "global" ? "Global" : "This repo"}</span>;
}

function AvailableSkills({ onUseSkill, mentionSkill }: SkillActions) {
  const [catalog, setCatalog] = useState<Skill[] | "unavailable">();
  const [requestId, retry] = useState(0);
  const [query, setQuery] = useState("");
  const [scope, setScope] = useState<Scope>("all");
  const [selection, select] = useState<string>();

  useEffect(() => {
    const request = new AbortController();
    fetchSkills(request.signal).then(skills => {
      if (!request.signal.aborted) setCatalog(skills);
    }).catch(() => {
      if (!request.signal.aborted) setCatalog("unavailable");
    });
    return () => request.abort();
  }, [requestId]);

  const shown = Array.isArray(catalog) ? filterSkills(catalog, query, scope) : [];
  const selected = shown.find(skill => skillKey(skill) === selection) ?? shown[0];
  const groups = [
    { label: "Standalone", skills: shown.filter(skill => !skill.name.startsWith("ce-")) },
    { label: "Compound engineering · ce-", skills: shown.filter(skill => skill.name.startsWith("ce-")) },
  ];
  const details = selected && Array.isArray(catalog) ? describeSkill(selected, catalog) : undefined;

  return (
    <div className="project-page">
      <header className="project-heading project-skills-header">
        <div><h1>Skills</h1>{Array.isArray(catalog) && catalog.length > 0 && <p className="project-facts">{skillFacts(catalog)}</p>}</div>
        {Array.isArray(catalog) && catalog.length > 0 && <div className="project-row">
          <label className="project-search"><Search size={16} aria-hidden="true" />
            <input type="search" aria-label="Filter skills" placeholder="Filter by name or use" value={query} onChange={event => setQuery(event.target.value)} />
          </label>
          <div className="project-scopes" role="group" aria-label="Scope">
            {SCOPES.map(([id, label]) => <button key={id} type="button" aria-pressed={scope === id} onClick={() => setScope(id)}>{label}</button>)}
          </div>
        </div>}
      </header>
      {catalog === undefined ? <p className="project-message" role="status">Loading skills…</p>
        : catalog === "unavailable" ? <div className="project-row project-message">
          <p role="alert">Skills unavailable.</p>
          <button className="project-link" type="button" onClick={() => { setCatalog(undefined); retry(id => id + 1); }}>Retry</button>
        </div>
        : !catalog.length ? <p className="project-message">No skills available.</p>
        : !selected || !details ? <p className="project-message" role="status">No skills match these filters.</p>
        : <div className="project-skills-grid">
          <div className="project-skill-list">
            {groups.filter(group => group.skills.length).map(group => <section key={group.label} className="project-skill-group">
              <h2>{group.label}<span>{group.skills.length}</span></h2>
              <ul>{group.skills.map(skill => <li key={skillKey(skill)}>
                <button className="project-skill-option" type="button" aria-pressed={selected === skill} onClick={() => select(skillKey(skill))}>
                  <span className="project-row"><code>{skill.name}</code><ScopeBadge skill={skill} /></span>
                  <span className="project-skill-preview">{skillSummary(skill)}</span>
                </button>
              </li>)}</ul>
            </section>)}
          </div>
          <article className="project-skill-detail">
            <header className="project-row"><h2><code>{selected.name}</code></h2><ScopeBadge skill={selected} />
              {selected.manualOnly && <span className="project-chip">Manual only</span>}
            </header>
            <p className="project-verbatim project-skill-summary">{details.summary || "No description supplied."}</p>
            {(onUseSkill || mentionSkill) && <div className="project-row project-skill-actions">
              {onUseSkill && <button className="project-primary" type="button" onClick={() => onUseSkill(selected.name)}>Use in a new session</button>}
              {mentionSkill && <button className="project-secondary" type="button" onClick={() => mentionSkill.insert(selected.name)}>Mention in “{mentionSkill.title}”</button>}
            </div>}
            {details.sections.map(section => <section className="project-skill-section" key={section.label}>
              <h3>{section.label}</h3>
              <ul>{section.text.map((line, i) => <li key={i}>{line}</li>)}</ul>
            </section>)}
            {details.related.length > 0 && <section className="project-skill-section">
              <h3>Related skills</h3>
              <div className="project-row">{details.related.map(skill => <button key={skillKey(skill)} className="project-skill-ref" type="button"
                title={`${skill.name} · ${skill.scope === "global" ? "Global" : "This repo"}`}
                onClick={() => { setScope("all"); setQuery(""); select(skillKey(skill)); }}>{skill.name}</button>)}</div>
            </section>}
          </article>
        </div>}
    </div>
  );
}
