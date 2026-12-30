import { StrictMode } from "react";
import { createRoot } from "react-dom/client";
import { createBrowserRouter, RouterProvider } from "react-router";
import {
  MutationCache,
  QueryCache,
  QueryClient,
  QueryClientProvider,
} from "@tanstack/react-query";
import "@/styles/index.css";
import { TooltipProvider } from "@/components/ui/tooltip";
import { Toaster } from "@/components/ui/sonner";
import { AppShell } from "@/components/shell";
import { ApiError } from "@/lib/api";
import { LoginPage } from "@/pages/login";
import { OverviewPage } from "@/pages/overview";
import { DevicesPage } from "@/pages/devices";
import { ActivityPage } from "@/pages/activity";
import { InterfacesPage } from "@/pages/interfaces";
import { NetworksPage } from "@/pages/networks";
import { FirewallPage } from "@/pages/firewall";
import { SettingsPage } from "@/pages/settings";
import { InternetPage } from "@/pages/internet";
import { LimitsPage } from "@/pages/limits";
import { UsagePage } from "@/pages/usage";
import { StartPage } from "@/pages/start";
import { DnsPage } from "@/pages/dns";
import { VpnPage } from "@/pages/vpn";
import { ToolsPage } from "@/pages/tools";
import { ConnectPage } from "@/pages/connect";
import { NotFoundPage } from "@/pages/not-found";

const onError = (e: Error) => {
  if (e instanceof ApiError && e.status === 401)
    void client.invalidateQueries({ queryKey: ["session"] });
};
const client = new QueryClient({
  queryCache: new QueryCache({ onError }),
  mutationCache: new MutationCache({ onError }),
  defaultOptions: { queries: { retry: 1 } },
});
const router = createBrowserRouter([
  { path: "/login", element: <LoginPage /> },
  {
    element: <AppShell />,
    children: [
      { path: "/", element: <OverviewPage /> },
      { path: "/devices", element: <DevicesPage /> },
      { path: "/activity", element: <ActivityPage /> },
      { path: "/interfaces", element: <InterfacesPage /> },
      { path: "/networks", element: <NetworksPage /> },
      { path: "/firewall", element: <FirewallPage /> },
      { path: "/internet", element: <InternetPage /> },
      { path: "/limits", element: <LimitsPage /> },
      { path: "/usage", element: <UsagePage /> },
      { path: "/start", element: <StartPage /> },
      { path: "/dns", element: <DnsPage /> },
      { path: "/vpn", element: <VpnPage /> },
      { path: "/tools", element: <ToolsPage /> },
      { path: "/connect", element: <ConnectPage /> },
      { path: "/settings", element: <SettingsPage /> },
      { path: "*", element: <NotFoundPage /> },
    ],
  },
]);

createRoot(document.getElementById("root")!).render(
  <StrictMode>
    <QueryClientProvider client={client}>
      <TooltipProvider>
        <RouterProvider router={router} />
        <Toaster />
      </TooltipProvider>
    </QueryClientProvider>
  </StrictMode>,
);
