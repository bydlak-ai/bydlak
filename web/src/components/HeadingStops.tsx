import { Fragment } from "react";

/**
 * Display headings end in a full stop ("SKILLS."). Rubik Mono One is
 * monospaced, so each stop gets a whole letter cell and floats away from its
 * word; `.wild-stop` pulls it back. Text is unchanged for screen readers.
 */
export function HeadingStops({ text }: { text: string }) {
  const parts = text.split(".");
  return <>{parts.map((part, i) => (
    <Fragment key={i}>{part}{i < parts.length - 1 && <span className="wild-stop">.</span>}</Fragment>
  ))}</>;
}
