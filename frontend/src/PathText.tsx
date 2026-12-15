import { Fragment } from "react";
import { visibleCommand } from "./a11y.ts";
import { pathParts } from "./paths.ts";

// PathText shows a path that, where it must wrap, wraps between its folders rather
// than inside a name: login.html, not login.h and tml. Control and invisible
// characters show as themselves (visibleCommand), so a path reads as the file it is.
export function PathText({ path }: { path: string }) {
  return (
    <>
      {pathParts(visibleCommand(path)).map((part, i) => (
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
export function PathEnds({ path: raw }: { path: string }) {
  const path = visibleCommand(raw);
  const cut = path.lastIndexOf("/") + 1;
  return (
    <code className="path-ends" title={path}>
      {cut > 0 && <span className="path-ends-folders">{path.slice(0, cut)}</span>}
      <span className="path-ends-name">{path.slice(cut)}</span>
    </code>
  );
}
