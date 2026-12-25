#pragma once // cgo includes it a second time, in _cgo_export.h

#include <stdbool.h>
#include <stdint.h>

// What the window tells, beside what the page says
enum { windowLeft, windowClose, windowMoved, windowFailed };

// All of these are only for the main thread, besides windowLater. There is one window at a time. Places are in points from the top left of the first
// screen, and those in it from its top left.
void windowLater(uintptr_t what);
bool windowOnMain(void);
void windowMake(const char *html);
void windowRun(const char *script);
void windowFree(bool given, int x, int y, int *free);
void windowFrame(int *w, int *h);
void windowPlace(int x, int y, int w, int h);
void windowStyle(bool framed);
void windowShow(bool atIcon, bool front);
void windowHide(void);
void windowEnd(void);
