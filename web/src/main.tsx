import { BrandingProvider } from "./branding";
import React from "react";
import ReactDOM from "react-dom/client";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import App from "./App";
import { UIProviders } from "./ui-patterns/providers";
import "./shadcn.css";
const client = new QueryClient({defaultOptions:{queries:{retry:1,refetchOnWindowFocus:false,refetchIntervalInBackground:false,staleTime:15000},mutations:{retry:false}}});
ReactDOM.createRoot(document.getElementById("root")!).render(<React.StrictMode><UIProviders><QueryClientProvider client={client}><BrandingProvider><App /></BrandingProvider></QueryClientProvider></UIProviders></React.StrictMode>);

if (import.meta.env.PROD && window.isSecureContext && "serviceWorker" in navigator) {
  void navigator.serviceWorker.register("/app-worker.js").catch((error: unknown) => {
    console.warn("Could not register the console offline page", error);
  });
}
