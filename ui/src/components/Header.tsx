import { Menu } from "lucide-react";
import { useNavigate } from "react-router-dom";

import { useAuth } from "../lib/AuthContext";

export function Header({ toggleNav }: { toggleNav?: () => void }) {
  const { user, logout } = useAuth();
  const navigate = useNavigate();

  const handleLogout = async () => {
    await logout();
    navigate("/login");
  };

  return (
    <header className="flex h-14 shrink-0 items-center justify-between border-b border-gray-200 bg-white px-3 sm:px-6">
      <span className="flex items-center gap-2">
        {toggleNav && (
          <button
            className="md:hidden"
            aria-label="Toggle navigation"
            onClick={toggleNav}
          >
            <Menu size={20} />
          </button>
        )}
        <img src="/logo-icon.png" alt="" className="h-6 w-6" />
        <span className="text-lg font-semibold tracking-tight">
          supar<span className="text-cyan-500">ship</span>
        </span>
      </span>
      {user && (
        <div className="flex items-center gap-3">
          <span className="hidden truncate text-sm text-gray-500 sm:block">
            {user.username}
          </span>
          <button
            onClick={handleLogout}
            className="rounded-md px-3 py-1.5 text-sm text-gray-600 transition-colors hover:bg-gray-100 hover:text-gray-900"
          >
            Sign out
          </button>
        </div>
      )}
    </header>
  );
}
