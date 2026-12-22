const IMAGE_EXT_RE = /\.(png|jpe?g|webp|gif)$/i;
const VIDEO_EXT_RE = /\.(mp4|webm)$/i;

export function isImagePath(path: string): boolean {
  return IMAGE_EXT_RE.test(path);
}

export function isVideoPath(path: string): boolean {
  return VIDEO_EXT_RE.test(path);
}

export function isMediaPath(path: string): boolean {
  return isImagePath(path) || isVideoPath(path);
}

// Appending a tiny media fragment encourages browsers to decode and display
// the first frame when paired with preload="metadata", without downloading
// the entire clip until the user presses play.
export function videoFirstFrameUrl(url: string): string {
  return url.includes("#") ? url : `${url}#t=0.001`;
}
