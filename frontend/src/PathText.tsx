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
