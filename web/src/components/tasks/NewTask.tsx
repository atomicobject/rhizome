import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Plus } from "lucide-react";
import { useRef, useState } from "react";

import { queryKeys } from "../../api/queryKeys";
import { setTasksDefaultLand, type TasksReport } from "../../api/tasks";
import { setChatDraftText } from "../chat/chatSession";
import { HeaderTool } from "../ConfiguredViewHeader";
import { usePopoverDismiss } from "../focusManagement";
import { notifyLocationChange } from "../locationStore";

function newTaskDraftPrompt(report: TasksReport): string {
  const ref = report.ref || "main";

  if (report.defaultLand === "in-place") {
    return `Draft a new scheduled task YAML file under .rhizome/tasks/ with explicit \`land: in-place\` targeting \`${ref}\` and explicit \`writes:\` patterns for the files it may commit. Leave existing task definitions unchanged.`;
  }

  if (report.defaultLand === "pr") {
    return `Draft a new scheduled task YAML file under .rhizome/tasks/ with explicit \`land: pr\` targeting \`${ref}\` for pull-request review. Leave existing task definitions unchanged.`;
  }

  return `Draft a new scheduled task YAML file under .rhizome/tasks/ targeting \`${ref}\` with an explicit \`land:\` value. Leave existing task definitions unchanged.`;
}

/** The header's New task: how a new task delivers its work, and a draft of one in chat. */
export function NewTask({ report }: { report: TasksReport }) {
  const client = useQueryClient();
  const root = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false);

  usePopoverDismiss(open, root, () => setOpen(false));

  const save = useMutation({
    mutationFn: setTasksDefaultLand,
    onSuccess: () => client.invalidateQueries({ queryKey: queryKeys.tasks.report() }),
  });

  const draftNewTask = () => {
    const draftKey = `new:task-draft-${Date.now().toString(36)}`;

    setChatDraftText(draftKey, newTaskDraftPrompt(report));
    window.history.pushState({ draftKey }, "", "/agent?session=");
    notifyLocationChange();
  };

  return (
    <div className="task-new" ref={root}>
      <HeaderTool
        icon={<Plus size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden />}
        label="New task"
        aria-expanded={open}
        onClick={() => setOpen(!open)}
      />
      {open && (
        <div className="task-new__panel">
          <label>
            Delivery default for new tasks
            <select
              disabled={save.isPending}
              value={report.defaultLand || ""}
              onChange={(event) => {
                const value = event.target.value;

                if (value === "pr" || value === "in-place" || value === "") save.mutate(value);
              }}
            >
              <option value="">No vault default</option>
              <option value="pr">Review by pull request</option>
              <option value="in-place">Commit on {report.ref || "main"}</option>
            </select>
          </label>
          <p>Existing task files and push settings stay unchanged.</p>
          {save.error && (
            <p className="rz-failure" role="alert">
              {save.error.message}
            </p>
          )}
          <button type="button" className="button" onClick={draftNewTask}>
            Draft new task
          </button>
        </div>
      )}
    </div>
  );
}
