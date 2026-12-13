import React from "react";
import { createRoot } from "react-dom/client";
import "@frostyard/frostui/tokens.css";
import "./style.css";

declare const __SUITE_VERSION__: string;

const params = new URLSearchParams(window.location.search);
const mode = params.get("mode") === "first-run" ? "First-run setup" : "Command center";
const root = document.getElementById("root");
if (!root) throw new Error("Candidate root is missing");

createRoot(root).render(
  <main>
    <h1>{mode}</h1>
    <p>ChairLift Wails candidate</p>
    <dl>
      <dt>FrostUI suite (Go)</dt>
      <dd>{params.get("go")}</dd>
      <dt>FrostUI suite (web)</dt>
      <dd>{__SUITE_VERSION__}</dd>
    </dl>
  </main>,
);
