import io
import json
from unittest.mock import Mock

import pytest
from driver import rehearse_retirement
from guard_assets.cleanup_lambda import GuardError, retire_reservation


def test_reservation_cleanup_is_scoped_and_repeatable():
    run = "rzm-0123456789ab"
    account = "0" * 12
    prefix = f"arn:aws:ecs:us-east-1:{account}:"
    arn = prefix + "task/" + run + "/" + "b" * 32
    task = {
        "taskArn": arn,
        "clusterArn": prefix + "cluster/" + run,
        "taskDefinitionArn": prefix + "task-definition/" + run + "-reserve:1",
        "group": run + ":reserve",
        "startedBy": run,
        "desiredStatus": "RUNNING",
        "tags": [
            {"key": "Role", "value": "reservation"},
            {"key": "RunId", "value": run},
        ],
    }
    ecs = Mock()
    for field in (
        "taskArn",
        "clusterArn",
        "taskDefinitionArn",
        "group",
        "startedBy",
        "tags",
    ):
        ecs.describe_tasks.return_value = {
            "tasks": [{**task, field: [] if field == "tags" else "foreign"}]
        }
        with pytest.raises(GuardError):
            retire_reservation(ecs, run, account, arn)
    ecs.stop_task.assert_not_called()
    ecs.describe_tasks.return_value = {"tasks": [task]}
    assert retire_reservation(ecs, run, account, arn) == {"retired": arn}
    task["desiredStatus"] = "STOPPED"
    retire_reservation(ecs, run, account, arn)
    ecs.stop_task.assert_called_once()


def test_no_local_stop_can_mask_failed_expiry_role():
    session, guard, trials = (
        Mock(),
        Mock(run="r", account="a"),
        Mock(reservations=["task"]),
    )
    guard.reservation_event.return_value = {"task": "task"}
    invoke = session.client.return_value.invoke
    invoke.return_value = {"StatusCode": 200, "FunctionError": "Unhandled"}
    with pytest.raises(RuntimeError):
        rehearse_retirement(session, guard, trials)
    trials._hosts.assert_not_called()
    invoke.return_value = {
        "StatusCode": 200,
        "Payload": io.BytesIO(json.dumps({"retired": "task"}).encode()),
    }
    rehearse_retirement(session, guard, trials)
    trials._hosts.assert_called_once_with(0)
    assert all(call.args == (1,) for call in trials.set_floor.call_args_list)
