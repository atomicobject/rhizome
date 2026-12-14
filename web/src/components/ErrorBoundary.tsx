import { Component, type ErrorInfo, type ReactNode } from "react";

import { isString } from "../api/parse";
import { reportRenderError, routeKind } from "../diagnostics/startClientDiagnostics";

type Props = {
  children: ReactNode;
  label?: string;
  resetKey?: unknown;
};

type State = {
  error: Error | null;
  report: string;
  copyStatus: string;
  info: ErrorInfo | null;
};

export class ErrorBoundary extends Component<Props, State> {
  state: State = {
    error: null,
    info: null,
    report: "",
    copyStatus: "",
  };

  static getDerivedStateFromError(error: Error): Partial<State> {
    return {
      error:
        error instanceof Error
          ? error
          : new Error(isString(error) ? error : "Unknown render failure"),
    };
  }

  componentDidCatch(error: Error, info: ErrorInfo) {
    this.setState({ info, report: reportRenderError(this.state.error) });
    console.error("Rhizome render error", error, info);
  }

  componentDidUpdate(prevProps: Props) {
    if (prevProps.resetKey !== this.props.resetKey && this.state.error) {
      this.reset();
    }
  }

  reset = () => {
    this.setState({ error: null, info: null, report: "", copyStatus: "" });
  };

  copyReport = async () => {
    try {
      await navigator.clipboard.writeText(this.state.report);
      this.setState({ copyStatus: "Report copied" });
    } catch {
      this.setState({ copyStatus: "Select the report above and copy it manually." });
    }
  };

  render() {
    if (!this.state.error) return this.props.children;

    const details = [
      this.state.error.stack || this.state.error.message,
      this.state.info?.componentStack,
    ]
      .filter(Boolean)
      .join("\n\n");

    return (
      <main className="app-error-boundary" role="alert">
        <p className="app-error-boundary__eyebrow">View error</p>
        <h1>{this.props.label || "Rhizome hit a render error"}</h1>
        <p>{this.state.error.message || "The current view could not render."}</p>
        <div className="app-error-boundary__actions">
          <button type="button" onClick={this.reset}>
            Try again
          </button>
          <button type="button" onClick={() => window.location.reload()}>
            Reload
          </button>
          {routeKind(window.location.pathname) === "notes" ? (
            <a href="/explorer">Open Explorer</a>
          ) : (
            <a href="/notes">Open Notes</a>
          )}
        </div>
        <label>
          Error report
          <textarea
            readOnly
            rows={4}
            value={this.state.report}
            onFocus={(event) => event.currentTarget.select()}
          />
        </label>
        <div className="app-error-boundary__actions">
          <button type="button" onClick={this.copyReport}>
            Copy report
          </button>
          <span role="status">{this.state.copyStatus}</span>
        </div>
        {details ? (
          <details className="app-error-boundary__details">
            <summary>Error details</summary>
            <p>Review the stack trace for private information before sharing it.</p>
            <pre>{details}</pre>
          </details>
        ) : null}
      </main>
    );
  }
}
