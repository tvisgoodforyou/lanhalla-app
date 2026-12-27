// Runs next to the page and passes on what the microphone hears.
registerProcessor('opname', class extends AudioWorkletProcessor {
  process([input]) {
    if (input[0]) this.port.postMessage(input[0].slice());
    return true;
  }
});
