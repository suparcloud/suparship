import { OrgIntegrationSettings } from "../src/components/IntegrationSettings";
import { createRoot } from "react-dom/client";
import { MemoryRouter, Routes, Route } from "react-router-dom";
import { AuthProvider } from "../src/lib/AuthContext";
import { RegistrySettings } from "../src/pages/RegistrySettings";
import { AppDetail } from "../src/pages/AppDetail";
import "../src/index.css";
createRoot(document.getElementById("root")!).render(
  <AuthProvider>
    <MemoryRouter initialEntries={[location.search.includes("integrations") ? "/integrations" : location.search.includes("registries") ? "/registries" : "/projects/voiceai/apps/voiceai-lk-sh"]}>
      <div className="bg-gray-50 min-h-screen p-6">
        <Routes>
          <Route path="/integrations" element={<OrgIntegrationSettings />} />
          <Route path="/registries" element={<RegistrySettings />} />
          <Route path="/projects/:project/apps/:app" element={<AppDetail />} />
        </Routes>
      </div>
    </MemoryRouter>
  </AuthProvider>,
);
