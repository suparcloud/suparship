import { createRoot } from "react-dom/client";
import { MemoryRouter, Routes, Route } from "react-router-dom";
import { AuthProvider } from "../src/lib/AuthContext";
import { AppDetail } from "../src/pages/AppDetail";
import "../src/index.css";
createRoot(document.getElementById("root")!).render(
  <AuthProvider>
    <MemoryRouter initialEntries={["/projects/voiceai/apps/voiceai-lk-sh"]}>
      <div className="bg-gray-50 min-h-screen p-6">
        <Routes>
          <Route path="/projects/:project/apps/:app" element={<AppDetail />} />
        </Routes>
      </div>
    </MemoryRouter>
  </AuthProvider>,
);
