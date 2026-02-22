import { FormEvent, useState } from "react";
import { useNavigate } from "react-router-dom";
import { setSession, type Role } from "../lib/auth";

export default function LoginPage() {
  const navigate = useNavigate();
  const [username, setUsername] = useState("admin@kalyx.local");
  const [password, setPassword] = useState("");
  const [role, setRole] = useState<Role>("ADMIN");
  const [ownerResellerId, setOwnerResellerId] = useState(0);
  const [userId, setUserId] = useState(1);
  const [error, setError] = useState("");

  const onSubmit = (event: FormEvent) => {
    event.preventDefault();
    if (!username || !password) {
      setError("Username and password are required.");
      return;
    }
    setError("");
    const authorization = `Basic ${window.btoa(`${username}:${password}`)}`;
    setSession({
      authorization,
      role,
      ownerResellerId,
      userId
    });
    navigate("/dashboard");
  };

  return (
    <div className="login-wrap">
      <form className="card login-card" onSubmit={onSubmit}>
        <h1>Kalyx Login</h1>
        <label>
          Username
          <input value={username} onChange={(e) => setUsername(e.target.value)} />
        </label>
        <label>
          Password
          <input type="password" value={password} onChange={(e) => setPassword(e.target.value)} />
        </label>
        <label>
          Role (demo)
          <select value={role} onChange={(e) => setRole(e.target.value as Role)}>
            <option value="ADMIN">ADMIN</option>
            <option value="RESELLER">RESELLER</option>
            <option value="SUBRESELLER">SUBRESELLER</option>
          </select>
        </label>
        <label>
          Owner Reseller ID (fallback)
          <input
            type="number"
            value={ownerResellerId}
            onChange={(e) => setOwnerResellerId(Number(e.target.value))}
          />
        </label>
        <label>
          User ID (fallback)
          <input type="number" value={userId} onChange={(e) => setUserId(Number(e.target.value))} />
        </label>
        {error ? <p className="error-text">{error}</p> : null}
        <button className="btn btn-primary" type="submit">
          Sign in
        </button>
      </form>
    </div>
  );
}
