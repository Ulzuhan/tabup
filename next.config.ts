import type { NextConfig } from "next";

const nextConfig: NextConfig = {
  serverExternalPackages: ["fs", "path", "crypto"],
  outputFileTracingRoot: "/opt/projects/splittrip",
};

export default nextConfig;