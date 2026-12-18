#!/usr/bin/env python3
"""Bootstrap Rhizome Cloud in an AWS child org with EnableService=false.

Creates the VPC, CloudFront distribution (*.cloudfront.net), S3 OAC buckets,
DynamoDB tables, KMS keys, separated IAM roles, ECR repos, and Secrets Manager
placeholders, applies stack-policy.json, and prints the exact Google OAuth
redirect URI and GitHub App callback/webhook URLs for out-of-band setup.
"""

import argparse
import json
from pathlib import Path
import re
import secrets
import subprocess

RUN_ID_RE = re.compile(r"^rzm-[0-9a-f]{12}$")


def aws(*args):
    result = subprocess.run(
        ["aws", *args, "--output", "json", "--no-cli-pager"],
        check=True,
        capture_output=True,
        text=True,
    )
    return json.loads(result.stdout) if result.stdout.strip() else {}


def generate_run_id():
    return "rzm-" + secrets.token_hex(6)


def build_create_params(run_id, create_oidc, github_subject):
    if not RUN_ID_RE.fullmatch(run_id):
        raise ValueError("run_id must match ^rzm-[0-9a-f]{12}$")
    return [
        {"ParameterKey": "RunId", "ParameterValue": run_id},
        {"ParameterKey": "EnableService", "ParameterValue": "false"},
        {"ParameterKey": "CreateGitHubOidcProvider", "ParameterValue": "true" if create_oidc else "false"},
        {"ParameterKey": "GitHubOidcSubject", "ParameterValue": github_subject},
    ]


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--stack", default="rhizome-cloud", help="CloudFormation stack name")
    parser.add_argument("--region", default="us-east-1", help="AWS region (must be us-east-1 for CloudFront WAF)")
    parser.add_argument("--run-id", default="", help="Optional RunId (rzm-<12 hex>); generated if omitted")
    parser.add_argument("--create-oidc", action="store_true", help="Create token.actions.githubusercontent.com OIDC provider")
    parser.add_argument(
        "--github-subject",
        default="repo:atomicobject/rhizome:environment:rhizome-cloud",
        help="GitHub OIDC subject allowed to assume DeployRole",
    )
    parser.add_argument("--dry-run", action="store_true", help="Print parameters and template path without calling AWS")
    args = parser.parse_args()

    if args.region != "us-east-1":
        raise SystemExit("Rhizome Cloud requires us-east-1 (CloudFront WAF + Nitro Sandboxes)")

    run_id = args.run_id or generate_run_id()
    params = build_create_params(run_id, args.create_oidc, args.github_subject)
    deploy_dir = Path(__file__).resolve().parent
    template = deploy_dir / "stack.yml"
    policy = deploy_dir / "stack-policy.json"

    if args.dry_run:
        print(json.dumps({"stack": args.stack, "region": args.region, "template": str(template), "parameters": params}, indent=2))
        return

    ident = aws("sts", "get-caller-identity")
    print(f"Bootstrapping stack {args.stack!r} in account {ident['Account']} ({args.region}) with RunId={run_id}...")

    aws(
        "cloudformation",
        "create-stack",
        "--region",
        args.region,
        "--stack-name",
        args.stack,
        "--template-body",
        f"file://{template}",
        "--stack-policy-body",
        f"file://{policy}",
        "--capabilities",
        "CAPABILITY_IAM",
        "--parameters",
        json.dumps(params),
    )
    subprocess.run(
        ["aws", "cloudformation", "wait", "stack-create-complete", "--region", args.region, "--stack-name", args.stack],
        check=True,
    )
    stack = aws("cloudformation", "describe-stacks", "--region", args.region, "--stack-name", args.stack)["Stacks"][0]
    outputs = {o["OutputKey"]: o["OutputValue"] for o in stack.get("Outputs", [])}

    print("\nBootstrap complete! Hand these exact URLs to IT / GitHub App setup:")
    print(f"  CloudFront Origin:         {outputs['CloudFrontOrigin']}")
    print(f"  Google OAuth Redirect URI: {outputs['GoogleOAuthRedirectUri']}")
    print(f"  GitHub App Callback URL:   {outputs['GitHubAppCallbackUrl']}")
    print(f"  GitHub Webhook URL:        {outputs['GitHubWebhookUrl']}")
    print(f"  DeployRoleArn (for CI):    {outputs['DeployRoleArn']}")
    print("\nNext: follow services/rhizome-cloud/RUNBOOK.md to populate Secrets Manager and enable serving.")


if __name__ == "__main__":
    main()
