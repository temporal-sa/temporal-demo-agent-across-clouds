<script>
  import { onMount } from "svelte";
  import { startStarfield } from "../lib/starfield.js";

  let { busy = false } = $props();
  let canvas;
  let controller;

  onMount(() => {
    controller = startStarfield(canvas);
    return () => controller?.destroy();
  });

  $effect(() => {
    controller?.setLoad(busy ? 0.35 : 0.05);
  });
</script>

<canvas bind:this={canvas} class="backdrop-canvas" aria-hidden="true"></canvas>
<div class="grid-floor" aria-hidden="true"></div>
