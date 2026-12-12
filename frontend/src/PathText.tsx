import { Fragment } from "react";
import { pathParts } from "./paths.ts";

// PathText shows a path that, where it must wrap, wraps between its folders rather
// than inside a name: login.html, not login.h and tml.
export function PathText({ path }: { path: string }) {
  return (
    <>
      {pathParts(path).map((part, i) => (
        <Fragment key={i}>
          {i > 0 && <wbr />}
          {part}
        </Fragment>
      ))}
    </>
  );
}

// PathEnds shows a path on one line that keeps its last name whole: where the line is
// too short, the folders before it are cut, since the name is what tells one file or
// folder from the next. The whole path is its tooltip.
export function PathEnds({ path }: { path: string }) {
  const cut = path.lastIndexOf("/") + 1;
  return (
    <code className="path-ends" title={path}>
      {cut > 0 && <span className="path-ends-folders">{path.slice(0, cut)}</span>}
      <span className="path-ends-name">{path.slice(cut)}</span>
    </code>
  );
}
