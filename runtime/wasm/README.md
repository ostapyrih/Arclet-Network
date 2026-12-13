The site serves web/java/ under /id/java/. The converter, WASM and class library
come from ostapyrih/Arclet at fdcfda7, apps/j2me/web/ (GPL-3.0).
Source and build instructions: https://github.com/ostapyrih/Arclet/tree/fdcfda7/apps/j2me
Run python3 sdk/tools/build_j2me_web.py in Arclet, then copy all three outputs
together. prepare.js wraps the converter in the J2PK v1 transport format.
