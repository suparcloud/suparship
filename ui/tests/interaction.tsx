import { Toaster } from "sonner";
import { ChangeReviews } from "../src/components/ChangeReviews";
import { OrgChangeReviewSettings, AppChangeReviewSettings } from "../src/components/ChangeReviewSettings";
import { OrgIntegrationSettings } from "../src/components/IntegrationSettings";
import { createRoot } from "react-dom/client";
import { createMemoryRouter, createRoutesFromElements, RouterProvider, Route } from "react-router-dom";
import { AuthProvider } from "../src/lib/AuthContext";
import { RegistrySettings } from "../src/pages/RegistrySettings";
import { AppDetail } from "../src/pages/AppDetail";
import "../src/index.css";
createRoot(document.getElementById("root")!).render(
  <AuthProvider>
    <Toaster />
    <div className="bg-gray-50 min-h-screen p-6">
      <RouterProvider router={createMemoryRouter(createRoutesFromElements(
        <>
          <Route path="/review-inbox" element={<ChangeReviews project="demo" app="api" environment="staging" />} />
          <Route path="/org-reviews" element={<OrgChangeReviewSettings />} />
          <Route path="/app-reviews" element={<AppChangeReviewSettings project="demo" data={{name:"api",project:"demo",components:[{name:"backend"}],environments:[{envName:"staging",envType:"staging"},{envName:"prod",envType:"prod"}]} as import("../src/types").AppDetail} />} />
          <Route path="/integrations" element={<OrgIntegrationSettings />} />
          <Route path="/registries" element={<RegistrySettings />} />
          <Route path="/projects/:project/apps/:app" element={<AppDetail />} />
        </>
      ), {initialEntries: [location.search.includes("review-inbox") ? "/review-inbox" : location.search.includes("org-reviews") ? "/org-reviews" : location.search.includes("app-reviews") ? "/app-reviews" : location.search.includes("integrations") ? "/integrations" : location.search.includes("registries") ? "/registries" : "/projects/voiceai/apps/voiceai-lk-sh"]})} />
    </div>
  </AuthProvider>,
);
