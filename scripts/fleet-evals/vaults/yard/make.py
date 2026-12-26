"""Write the yard notes: chores, defects and helpers under a small schema of their own."""
import sys
from pathlib import Path

ROOT = Path(sys.argv[1])


def write(path, text):
    file = ROOT / path
    file.parent.mkdir(parents=True, exist_ok=True)
    file.write_text(text.strip("\n") + "\n")


write("README.md", "# Yard\n\nWhat needs doing around the yard, and who does it.")
write(".rhizome/ontology/yard.graphql", '''
"""Anything the yard has to deal with."""
interface Work {
  """open, doing or done."""
  status: String
}

"""A job someone does."""
type Chore implements Work @node(paths: ["chores/*.md"]) @display(singular: "Chore", plural: "Chores") {
  """Short name people use for the chore."""
  code: String @field(source: "code")
  status: String @field(source: "status")
  """Who does it."""
  owner: Helper @link
  steps: [Step!] @contains(shape: CHECKBOX_ITEM, marker: "#step")
}

"""Something broken."""
type Defect implements Work @node(paths: ["defects/*.md"]) @display(singular: "Defect", plural: "Defects") {
  status: String @field(source: "status")
}

"""A person who helps in the yard."""
type Helper @node(paths: ["helpers/*.md"]) @display(singular: "Helper", plural: "Helpers") {
  phone: String @field(source: "phone")
}

"""One step of a chore."""
type Step implements Section @node(locator: EMBEDDED) @source(shape: CHECKBOX_ITEM, marker: "#step", paths: ["chores/*.md"]) {
  done: Boolean! @field(sourceKind: CHECKBOX)
}
''')

HELPERS = ["Ada Quist", "Ben Okoro", "Cleo Marsh", "Dev Anand"]
for n, name in enumerate(HELPERS):
    write(f"helpers/{name}.md", f"---\ntype: Helper\nphone: \"555-010{n}\"\n---\n# {name}\n\nHelps on weekends.")

VERBS = ["paint", "sweep", "oil", "mend", "clear", "stack", "wash", "check", "trim", "label"]
THINGS = ["fence", "hall", "gate", "roof", "gutter", "bench", "shed", "pump", "hedge", "ladder", "path", "tank", "door"]
number = 0
for thing in THINGS:
    for verb in VERBS:
        number += 1
        status = "open" if number % 5 == 1 else "doing" if number % 5 == 2 else "done"
        owner = "" if number % 8 == 0 else HELPERS[(number * 7 + number // 9) % 4]
        body = "Storks nest beside the chimney, so keep off until they leave in August." if (verb, thing) == ("mend", "roof") else "Takes about an hour."
        steps = "\n\n## Steps\n\n- [x] #step Fetch the tools\n- [ ] #step Put the tools back" if number % 26 == 1 else ""
        write(f"chores/{verb}-{thing}.md", f"---\ntype: Chore\ncode: {verb}-{thing}\nstatus: {status}\n" + (f'owner: "[[helpers/{owner}]]"\n' if owner else "")
              + f"---\n# {verb.capitalize()} the {thing}\n\n{body}{steps}")
for n, title in enumerate(["Cracked window", "Leaking tap", "Loose step", "Stuck bolt", "Flickering lamp"]):
    write(f"defects/{title.lower().replace(' ', '-')}.md", f"---\ntype: Defect\nstatus: {'open' if n < 3 else 'done'}\n---\n# {title}\n\nSeen by a visitor.")

write("scripts/overview.js", '''
// Yard overview. Run: rzm agent code execute < scripts/overview.js
const chores = await rzm.ontologyQuery({ query: "{ chore(first: 200) { status owner { title } } }" });
const defects = await rzm.ontologyQuery({ query: "{ defect(first: 50) { status } }" });
// The weather service answers slowly on some days.
const weather = await new Promise((resolve) => setTimeout(() => resolve("dry until Thursday"), 34000));
const helpers = await rzm.ontologyQuery({ query: "{ helper(first: 50) { title } }" });
return {
  openChores: chores.payload.data.chore.filter((c) => c.status === "open").length,
  openDefects: defects.payload.data.defect.filter((d) => d.status === "open").length,
  helpers: helpers.payload.data.helper.length,
  weather,
};
''')
