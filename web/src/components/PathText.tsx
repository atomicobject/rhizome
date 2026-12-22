import { Fragment } from "react";

/** A path in mono that wraps after a slash, so a long one breaks between its folders. */
export function PathText({ path }: { path: string }) {
  return (
    <code className="path-text">
      {path.split("/").map((part, index) => (
        <Fragment key={index}>
          {index > 0 && (
            <>
              /<wbr />
            </>
          )}
          {part}
        </Fragment>
      ))}
    </code>
  );
}
