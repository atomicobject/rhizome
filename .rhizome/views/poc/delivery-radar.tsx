// Efforts by status, with the open one in the leaf and the spec pipeline under the list.
import {
  Answer,
  Ask,
  Band,
  Empty,
  Leaf,
  LeafAction,
  LeafItem,
  Ledger,
  Names,
  NodeLink,
  RelativeTime,
  Row,
  StatusMark,
  isTerminalValue,
  sectionStatus,
  typedRootCoverage,
  useGraphQL,
  useLedgerSelection,
  useTypeDocs,
  useViewHeader,
  type EnumValueDoc,
  type ViewNodeRef,
} from "@rhizome/kit";
import { ArrowUpRight } from "lucide-react";
import { useState } from "react";

type Link = { ref: ViewNodeRef; title: string };
type Effort = {
  ref: ViewNodeRef;
  id: string;
  name: string;
  status: string;
  summary: string | null;
  createdAt: string;
  updatedAt: string | null;
  owner: Link | null;
  governingSpecs: Link[];
};
type Specs = { specStatus: string }[];
type Data = { effortNote: Effort[]; technicalSpec: Specs; productSpec: Specs; experienceSpec: Specs };

const REF = `ref { notePath kind fragment nodeId structural }`;
const QUERY = `query DeliveryRadar {
  effortNote(first: 200, sort: [{ field: "createdAt", direction: desc }]) {
    ${REF} id name status summary createdAt updatedAt
    owner { ${REF} title }
    governingSpecs { ... on Note { ${REF} title } }
  }
  technicalSpec(first: 500) { specStatus }
  productSpec(first: 500) { specStatus }
  experienceSpec(first: 500) { specStatus }
}`;

const TYPES = ["EffortNote", "TechnicalSpec"];
const COLUMNS = [
  { label: "Effort" },
  { label: "Governing specs", width: "minmax(0, 0.45fr)", narrow: "hide" },
  { label: "Changed", width: "72px", align: "end" },
] as const;

export default function DeliveryRadar() {
  const query = useGraphQL<Data>(QUERY);
  const types = useTypeDocs(TYPES);
  const { shown } = useViewHeader(null);
  const [bands, setBands] = useState<Record<string, boolean>>({});

  // Statuses and their order come from the schema.
  const statusesOf = (type: string, field: string) =>
    types.docs[type]?.fields.find(({ name }) => name === field)?.enum?.values ?? [];
  const statuses = statusesOf("EffortNote", "status");

  const efforts = query.data?.effortNote ?? [];
  const groups = statuses
    .map((status) => ({ status, rows: efforts.filter((effort) => effort.status === status.name) }))
    .filter(({ rows }) => rows.length > 0);
  const isOpen = (status: (typeof statuses)[number]) => bands[status.name] ?? !isTerminalValue(status);
  const visible = groups.flatMap(({ status, rows }) => (isOpen(status) ? rows : []));
  const selection = useLedgerSelection({ ids: visible.map((effort) => effort.ref.notePath), param: "effort" });
  const open = visible.find((effort) => effort.ref.notePath === selection.selected);
  const live = groups.filter(({ status }) => !isTerminalValue(status)).flatMap(({ rows }) => rows);

  const { technicalSpec = [], productSpec = [], experienceSpec = [] } = query.data ?? {};
  const specs = [...technicalSpec, ...productSpec, ...experienceSpec];
  const pipeline = statusesOf("TechnicalSpec", "specStatus")
    .map(({ name, label = name }) => ({ label, count: specs.filter((spec) => spec.specStatus === name).length }))
    .filter(({ count }) => count > 0)
    .map(({ label, count }) => `${count} ${label.toLowerCase()}`);

  return (
    <main>
      {!shown && <h1 className="sr-only">Delivery Radar</h1>}
      <Ledger
        label="Efforts"
        what="efforts"
        columns={COLUMNS}
        status={types.isLoading ? { status: "loading" } : sectionStatus(query)}
        partial={
          types.error
            ? `The statuses could not be read: ${types.error.message}`
            : typedRootCoverage(query.data)?.effortNote?.nextOffset != null && "These are the 200 efforts started last."
        }
        selection={selection}
        foot={pipeline.length > 0 && `${specs.length} specs: ${pipeline.join(", ")}`}
        answer={
          groups.length > 0 && (
            <Answer
              verdict={
                live.length === 0
                  ? "No effort is under way."
                  : `${live.length} ${live.length === 1 ? "effort is" : "efforts are"} under way.`
              }
            >
              {efforts.length - live.length} finished.
            </Answer>
          )
        }
        leaf={open && <EffortLeaf effort={open} statuses={statuses} />}
      >
        {groups.map(({ status, rows }) => [
          <Band
            key={status.name}
            title={status.label ?? status.name}
            count={rows.length}
            open={isOpen(status)}
            onToggle={() => setBands((all) => ({ ...all, [status.name]: !isOpen(status) }))}
          />,
          isOpen(status) &&
            rows.map((effort) => (
              <Row
                key={effort.ref.notePath}
                id={effort.ref.notePath}
                node={effort.ref}
                mark={<StatusMark value={effort.status} values={statuses} hideLabel />}
                title={effort.name}
                detail={effort.summary}
              >
                <Names names={effort.governingSpecs.map((spec) => spec.title)} />
                {effort.updatedAt && <RelativeTime value={effort.updatedAt} />}
              </Row>
            )),
        ])}
        {efforts.length === 0 && (
          <Empty title="No efforts yet">An effort appears here once someone opens one for a piece of work.</Empty>
        )}
      </Ledger>
    </main>
  );
}

function EffortLeaf({ effort, statuses }: { effort: Effort; statuses: EnumValueDoc[] }) {
  return (
    <Leaf
      kind={
        <>
          Effort <code>{effort.id}</code>
        </>
      }
      aside={
        <>
          Started <RelativeTime value={effort.createdAt} />
        </>
      }
      title={effort.name}
      lead={effort.summary}
      facts={[
        { label: "Status", value: <StatusMark value={effort.status} values={statuses} /> },
        { label: "Owner", value: effort.owner && <NodeLink node={effort.owner.ref}>{effort.owner.title}</NodeLink> },
        {
          label: "Governing specs",
          count: effort.governingSpecs.length,
          value: effort.governingSpecs.length > 0 && (
            <ul>
              {effort.governingSpecs.map((spec) => (
                <LeafItem key={spec.ref.notePath}>
                  <NodeLink node={spec.ref}>{spec.title}</NodeLink>
                </LeafItem>
              ))}
            </ul>
          ),
        },
      ]}
      actions={
        <>
          <LeafAction icon={<ArrowUpRight />} shortcut="Enter" node={effort.ref}>
            Open
          </LeafAction>
          <Ask text={`Help me with the effort ${effort.id}, in ${effort.ref.notePath}.\n\n`} />
        </>
      }
    />
  );
}
