/* Optional helper-only shared object. Never linked into the Go node. */
#include <X11/Xlib.h>
#include <X11/Xutil.h>
#include <X11/Xatom.h>
#include <X11/extensions/XShm.h>
#include <X11/extensions/XTest.h>
#include <X11/extensions/scrnsaver.h>
#include <sys/ipc.h>
#include <sys/shm.h>
#include <stdint.h>
#include <stdlib.h>
#include <string.h>

static unsigned long property(Display *d, Window win, const char *key, Atom type) {
    Atom actual;
    int bits;
    unsigned long count, left, out = 0;
    unsigned char *data = NULL;
    if (XGetWindowProperty(d, win, XInternAtom(d, key, False), 0, 1,
            False, type, &actual, &bits, &count, &left, &data) == Success &&
        actual == type && bits == 32 && count == 1 && data)
        out = *(unsigned long *)data;
    if (data) XFree(data);
    return out;
}

static int target(Display *d, Window win, unsigned long pid, int width, int height) {
    XWindowAttributes a;
    return win && XGetWindowAttributes(d, win, &a) && a.map_state == IsViewable &&
        a.width == width && a.height == height &&
        property(d, win, "_NET_WM_PID", XA_CARDINAL) == pid;
}

/* XShm only reads this drawable. Never substitute the root window. */
int capture(unsigned long win, unsigned long pid, int width, int height, uint8_t *rgb) {
    Display *d = XOpenDisplay(NULL);
    if (!d) return 0;
    int ok = 0;
    XImage *im = NULL;
    XShmSegmentInfo segment = {0};
    if (!target(d, win, pid, width, height) || !XShmQueryExtension(d) ||
        width <= 0 || height <= 0 || (int64_t)width*height > 24*1024*1024) goto done;
    XWindowAttributes a;
    if (!XGetWindowAttributes(d, win, &a)) goto done;
    im = XShmCreateImage(d, a.visual, a.depth, ZPixmap, NULL, &segment, width, height);
    if (!im || im->red_mask != 0xff0000 || im->green_mask != 0xff00 || im->blue_mask != 255) goto done;
    segment.shmid = shmget(IPC_PRIVATE, (size_t)im->bytes_per_line*height, IPC_CREAT|0600);
    if (segment.shmid < 0) goto done;
    segment.shmaddr = shmat(segment.shmid, NULL, 0);
    if (segment.shmaddr == (char *)-1) {
        shmctl(segment.shmid, IPC_RMID, NULL);
        goto done;
    }
    im->data = segment.shmaddr;
    segment.readOnly = False;
    shmctl(segment.shmid, IPC_RMID, NULL);
    if (XShmAttach(d, &segment)) {
        XSync(d, False);
        if (XShmGetImage(d, win, im, 0, 0, AllPlanes)) {
            for (int y=0; y<height; ++y)
                for (int x=0; x<width; ++x) {
                    unsigned long c = XGetPixel(im,x,y);
                    *rgb++ = c>>16;
                    *rgb++ = c>>8;
                    *rgb++ = c;
                }
            ok = target(d, win, pid, width, height);
        }
        XShmDetach(d, &segment);
        XSync(d, False);
    }
    shmdt(segment.shmaddr);
done:
    if (im) { im->data = NULL; XDestroyImage(im); }
    XCloseDisplay(d);
    return ok;
}

/* Verify idle time and foreground ownership again for every click. */
int click(unsigned long win, unsigned long pid, int width, int height,
          int x, int y, unsigned int button, unsigned int block) {
    Display *d = XOpenDisplay(NULL);
    if (!d) return 0;
    Window root = DefaultRootWindow(d), hit;
    int sx, sy, wx, wy, major, minor, event, error, result = 0;
    XScreenSaverInfo *info = XScreenSaverAllocInfo();
    if (!info || !XScreenSaverQueryInfo(d, root, info) ||
        !XTestQueryExtension(d, &event, &error, &major, &minor)) goto done;
    if (info->idle < block) { result = -1; goto done; }
    if (!target(d, win, pid, width, height) ||
        property(d, root, "_NET_ACTIVE_WINDOW", XA_WINDOW) != win ||
        !XTranslateCoordinates(d, win, root, x, y, &sx, &sy, &hit) ||
        !XTranslateCoordinates(d, root, root, sx, sy, &wx, &wy, &hit) ||
        hit != win) goto done;
    result = XTestFakeMotionEvent(d, -1, sx, sy, CurrentTime) &&
        XTestFakeButtonEvent(d, button, True, CurrentTime) &&
        XTestFakeButtonEvent(d, button, False, CurrentTime);
    XSync(d, False);
done:
    if (info) XFree(info);
    XCloseDisplay(d);
    return result;
}
