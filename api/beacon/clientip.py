"""The visitor's address, as reported by the proxy in front of Beacon."""
import os

from fastapi import Request


def client_ip(request: Request) -> str:
    # Set BEACON_CLIENT_IP_HEADER (e.g. CF-Connecting-IP) only when every request passes through that proxy.
    header = os.getenv("BEACON_CLIENT_IP_HEADER")
    if header and (value := request.headers.get(header)):
        return value.strip()
    forwarded = request.headers.get("x-forwarded-for")
    if forwarded:
        # Rightmost hop is the one our own proxy appended; earlier hops are client-controlled.
        return forwarded.split(",")[-1].strip()
    return request.client.host if request.client else ""
