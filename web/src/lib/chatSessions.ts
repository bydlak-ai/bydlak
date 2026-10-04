import type { SessionSummary } from "./api";

export function recentChatSessions(sessions: SessionSummary[], draftId: string | null): SessionSummary[] {
  return sessions
    .filter((session) => session.id !== draftId)
    .sort((a, b) => b.updated_at - a.updated_at)
    .slice(0, 3);
}
