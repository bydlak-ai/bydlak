import { useEffect, useState, type ComponentProps } from "react";
import { Activity, BookOpen } from "lucide-react";

import { fetchSkills, type Skill } from "@/lib/skills";
import { ActivityView } from "./ActivityView";
import { PanelNavigation } from "./PanelNavigation";

const PAGES = [
  { id: "activity", label: "Agent activity", icon: Activity },
  { id: "skills", label: "Skills", icon: BookOpen },
] as const;

type ProjectPage = (typeof PAGES)[number]["id"];

export function ProjectView(props: ComponentProps<typeof ActivityView>) {
  const [page, setPage] = useState<ProjectPage>("activity");

  return (
    <PanelNavigation label="Project" pages={PAGES} selected={page} onSelect={setPage}>
      <h2 className="mb-3 text-sm font-medium text-text">
        {page === "activity" ? "Agent activity" : "Available skills"}
      </h2>
      <div hidden={page !== "activity"}>
        <ActivityView {...props} />
      </div>
      {page === "skills" && <AvailableSkills />}
    </PanelNavigation>
  );
}

function AvailableSkills() {
  const [skills, setSkills] = useState<Skill[] | null>(null);
  const [failed, setFailed] = useState(false);

  useEffect(() => {
    const request = new AbortController();
    fetchSkills(request.signal).then(setSkills).catch(() => {
      if (!request.signal.aborted) setFailed(true);
    });
    return () => request.abort();
  }, []);

  if (failed) return <p role="alert" className="text-[12px] text-red">Could not load skills.</p>;
  if (skills === null) return <p role="status" className="text-[12px] text-faint">Loading skills…</p>;
  if (skills.length === 0) return <p className="text-[12px] text-faint">No skills available.</p>;

  return (
    <ul className="space-y-1">
      {skills.map((skill) => (
        <li key={`${skill.scope}:${skill.name}`} className="rounded-md border border-line/60 px-2.5 py-1.5">
          <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
            <span className="min-w-0 break-words text-[12.5px] text-text">{skill.name}</span>
            <span className="text-[11.5px] text-muted">{skill.scope === "global" ? "Global" : "Local"}</span>
            {skill.manualOnly && <span className="text-[11.5px] text-muted">Manual only</span>}
          </div>
          {skill.description && <p className="break-words text-[11.5px] text-muted">{skill.description}</p>}
        </li>
      ))}
    </ul>
  );
}
