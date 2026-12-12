import React from "react";

interface Props {
  title: string;
}

export function Widget({ title }: Props) {
  return <div className="widget">{title}</div>;
}

export const Badge = (props: Props) => {
  return <span>{props.title}</span>;
};
