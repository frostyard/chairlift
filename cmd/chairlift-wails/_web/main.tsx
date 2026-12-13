import React from "react";
import { createRoot } from "react-dom/client";
import { readProbe } from "./probe.ts";
import "@frostyard/frostui/tokens.css";
import "./style.css";

declare const __SUITE_VERSION__: string;

const { heading, goVersion } = readProbe(window.location.search);
const root = document.getElementById("root");
if (!root) throw new Error("Candidate root is missing");

createRoot(root).render(
  <main>
    <h1>{heading}</h1>
    <p>ChairLift Wails candidate</p>
    <dl>
      <dt>FrostUI suite (Go)</dt>
      <dd>{goVersion}</dd>
      <dt>FrostUI suite (web)</dt>
      <dd>{__SUITE_VERSION__}</dd>
    </dl>
  </main>,
);
