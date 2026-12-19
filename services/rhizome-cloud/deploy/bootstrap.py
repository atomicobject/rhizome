#!/usr/bin/env python3
"""Bootstrap Rhizome Cloud in an AWS child org with EnableService=false.

Creates the VPC, CloudFront distribution (*.cloudfront.net), S3 OAC buckets,
DynamoDB tables, KMS keys, separated IAM roles, ECR repos, auto-generated
OriginVerifySecret, and Secrets Manager placeholders, applies stack-policy.json,
and prints the exact Workspace sign-in and GitHub App callback/webhook
URLs for out-of-band setup.
"""

import argparse
import json
from pathlib import Path
import re
import secrets
import subprocess

RUN_ID_RE = re.compile(r"^rzm-[0-9a-f]{12}$")
AMI_RE = re.compile(r"^ami-[0-9a-f]{8,17}$")
AL2023_ARM64_SSM_PARAM = "/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-default-arm64"
CFN_INLINE_TEMPLATE_MAX_BYTES = 51200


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


def resolve_al2023_arm64_ami(region):
    out = aws("ssm", "get-parameter", "--region", region, "--name", AL2023_ARM64_SSM_PARAM)
    ami_id = out["Parameter"]["Value"]
    if not AMI_RE.fullmatch(ami_id):
        raise ValueError(f"unexpected AMI ID from SSM: {ami_id!r}")
    return ami_id


def build_create_params(run_id, create_oidc, github_subject, publisher_ami_id="", workspace_auth="oidc"):
    if workspace_auth not in ("oidc", "saml"):
        raise ValueError("workspace_auth must be oidc or saml")
    if not RUN_ID_RE.fullmatch(run_id):
        raise ValueError("run_id must match ^rzm-[0-9a-f]{12}$")
    if publisher_ami_id and not AMI_RE.fullmatch(publisher_ami_id):
        raise ValueError("publisher_ami_id must match ^ami-[0-9a-f]{8,17}$")
    params = [
        {"ParameterKey": "WorkspaceAuth", "ParameterValue": workspace_auth},
        {"ParameterKey": "RunId", "ParameterValue": run_id},
        {"ParameterKey": "EnableService", "ParameterValue": "false"},
        {"ParameterKey": "CreateGitHubOidcProvider", "ParameterValue": "true" if create_oidc else "false"},
        {"ParameterKey": "GitHubOidcSubject", "ParameterValue": github_subject},
    ]
    if publisher_ami_id:
        params.append({"ParameterKey": "PublisherAmiId", "ParameterValue": publisher_ami_id})
    return params


def check_inline_template_limit(template_path):
    size = Path(template_path).stat().st_size
    if size > CFN_INLINE_TEMPLATE_MAX_BYTES:
        raise ValueError(
            f"{template_path} is {size} bytes, exceeding CloudFormation's {CFN_INLINE_TEMPLATE_MAX_BYTES}-byte inline limit; pass --template-bucket"
        )
    return size


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--stack", default="rhizome-cloud", help="CloudFormation stack name")
    parser.add_argument("--region", default="us-east-1", help="AWS region (must be us-east-1 for CloudFront WAF)")
    parser.add_argument("--workspace-auth", choices=("oidc", "saml"), default="oidc")
    parser.add_argument("--run-id", default="", help="Optional RunId (rzm-<12 hex>); generated if omitted")
    parser.add_argument("--publisher-ami-id", default="", help="Pinned ARM64 AL2023 AMI ID (resolved via SSM if omitted)")
    parser.add_argument("--template-bucket", default="", help="Optional private S3 bucket for --template-url upload")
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
    deploy_dir = Path(__file__).resolve().parent
    template = deploy_dir / "stack.yml"
    policy = deploy_dir / "stack-policy.json"

    if not args.template_bucket:
        template_bytes = check_inline_template_limit(template)
    else:
        template_bytes = template.stat().st_size

    if args.dry_run:
        params = build_create_params(run_id, args.create_oidc, args.github_subject, args.publisher_ami_id, args.workspace_auth)
        print(
            json.dumps(
                {
                    "stack": args.stack,
                    "region": args.region,
                    "template": str(template),
                    "template_bytes": template_bytes,
                    "parameters": params,
                },
                indent=2,
            )
        )
        return

    ami_id = args.publisher_ami_id or resolve_al2023_arm64_ami(args.region)
    params = build_create_params(run_id, args.create_oidc, args.github_subject, ami_id, args.workspace_auth)

    ident = aws("sts", "get-caller-identity")
    print(f"Bootstrapping stack {args.stack!r} in account {ident['Account']} ({args.region}) with RunId={run_id}, PublisherAmiId={ami_id}...")

    template_args = ["--template-body", f"file://{template}"]
    if args.template_bucket:
        key = f"cfn/{args.stack}-{run_id}-stack.yml"
        subprocess.run(["aws", "s3", "cp", str(template), f"s3://{args.template_bucket}/{key}", "--no-cli-pager"], check=True)
        template_args = ["--template-url", f"https://{args.template_bucket}.s3.{args.region}.amazonaws.com/{key}"]

    aws(
        "cloudformation",
        "create-stack",
        "--region",
        args.region,
        "--stack-name",
        args.stack,
        *template_args,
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
    print(f"  CloudFront Origin:          {outputs['CloudFrontOrigin']}")
    if args.workspace_auth == "saml":
        print(f"  SAML Entity ID:             {outputs['CloudFrontOrigin']}")
        print(f"  SAML ACS URL:               {outputs['SamlAcsUrl']}")
    else:
        print(f"  Google OAuth Redirect URI:  {outputs['GoogleOAuthRedirectUri']}")
    print(f"  GitHub App Callback URL:    {outputs['GitHubAppCallbackUrl']}")
    print(f"  GitHub Webhook URL:         {outputs['GitHubWebhookUrl']}")
    print(f"  PublisherKeyIssuerRoleArn:  {outputs['PublisherKeyIssuerRoleArn']}")
    print(f"  DeployRoleArn (for CI):     {outputs['DeployRoleArn']}")
    print("\nNext: follow services/rhizome-cloud/RUNBOOK.md to populate Secrets Manager and enable serving.")


if __name__ == "__main__":
    main()
