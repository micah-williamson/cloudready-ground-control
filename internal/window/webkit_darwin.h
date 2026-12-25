#pragma once // cgo includes it a second time, in _cgo_export.h

#include <stdbool.h>
#include <stdint.h>

// What the window tells, beside what the page says
enum { windowLeft, windowClose, windowMoved, windowQuit, windowFailed };

// The two windows
enum { windowSmall, windowApart };

// All of these are only for the main thread, besides windowLater. The first number says which window. Places are in points from the top left of the first
// screen, and those in it from its top left.
void windowLater(uintptr_t what);
bool windowOnMain(void);
void windowMake(int which, const char *html, const char *title, const char *icon, int leastW, int leastH);
void windowRun(int which, const char *script);
void windowFree(bool given, int x, int y, int *free);
void windowFrame(int *w, int *h);
void windowPlace(int which, int x, int y, int w, int h);
void windowStyle(int which, bool framed);
void windowShow(int which, bool atIcon, bool front);
void windowHide(int which);
void windowEnd(int which);

// For the tests: whether it is on the screen, and what its yellow button does
bool windowSeen(int which);
void windowMinimize(int which);
const char *windowNoted(void);
