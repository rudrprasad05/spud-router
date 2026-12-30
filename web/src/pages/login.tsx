import { useState } from "react";
import { Navigate } from "react-router";
import { useQueryClient } from "@tanstack/react-query";
import { Brand } from "@/components/kana/brand";
import { TextField } from "@/components/field";
import { Button } from "@/components/ui/button";
import { ErrorBanner } from "@/components/kana/page";
import { signIn, useSession } from "@/lib/api";

export function LoginPage() {
  const session = useSession();
  const qc = useQueryClient();
  const [code, setCode] = useState("");
  const [password, setPassword] = useState("");
  const [again, setAgain] = useState("");
  const [app, setApp] = useState<string | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  if (session.data?.signedIn) return <Navigate to="/" replace />;
  const setup = session.data?.setup;
  const submit = async (e: React.FormEvent) => {
    e.preventDefault();
    if (setup && password !== again)
      return setError("The two passwords are not the same.");
    setBusy(true);
    setError("");
    try {
      const r = await signIn(
        setup ? "setup" : "login",
        setup ? { code, password } : { password, code: app ?? "" },
      );
      if (r === "code") setApp("");
      else await qc.resetQueries();
    } catch (err) {
      setError((err as Error).message);
    }
    setBusy(false);
  };
  return (
    <main className="grid min-h-screen place-items-center p-4">
      <div className="flex w-full max-w-[400px] flex-col items-center gap-6">
        <Brand />
        {session.isError ? (
          <ErrorBanner
            message={session.error.message}
            onRetry={() => session.refetch()}
          />
        ) : session.data ? (
          <form
            onSubmit={submit}
            className="flex w-full flex-col gap-4 rounded-lg border bg-card p-6"
          >
            <div>
              <h1 className="text-xl">
                {setup ? "Set up your router" : "Sign in"}
              </h1>
              {setup ? (
                <p className="mt-1 text-[13px] text-muted-foreground">
                  The setup code is in the container log:{" "}
                  <span className="figures">docker logs spudrouter</span>
                </p>
              ) : null}
            </div>
            {setup ? (
              <TextField
                label="Setup code"
                value={code}
                onChange={setCode}
                mono
                required
                autoComplete="off"
              />
            ) : null}
            <TextField
              label="Password"
              type="password"
              value={password}
              onChange={setPassword}
              required
              autoFocus={!setup}
              hint={setup ? "At least 10 characters." : undefined}
              autoComplete={setup ? "new-password" : "current-password"}
            />
            {setup ? (
              <TextField
                label="Password again"
                type="password"
                value={again}
                onChange={setAgain}
                required
                autoComplete="new-password"
              />
            ) : null}
            {app !== null ? (
              <TextField
                label="Code from your authenticator app"
                mono
                inputMode="numeric"
                autoComplete="one-time-code"
                value={app}
                onChange={setApp}
                required
                autoFocus
              />
            ) : null}
            {error ? (
              <p role="alert" className="text-[13px] text-destructive">
                {error}
              </p>
            ) : null}
            <Button type="submit" disabled={busy}>
              {setup ? "Create password" : "Sign in"}
            </Button>
          </form>
        ) : null}
      </div>
    </main>
  );
}
