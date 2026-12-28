"""API keys. Everything under /api needs one, except the short public list below."""
import hashlib
import hmac
import os
import secrets
from datetime import datetime

from fastapi import APIRouter, Depends, HTTPException, Request
from fastapi.responses import JSONResponse
from pydantic import BaseModel, ConfigDict, Field
from sqlalchemy import String, select
from sqlalchemy.orm import Mapped, Session, mapped_column

from ..db import Base, SessionLocal, UTCDateTime, get_db, utcnow

router = APIRouter(tags=["apikeys"])


class APIKey(Base):
    __tablename__ = "api_keys"

    id: Mapped[int] = mapped_column(primary_key=True)
    name: Mapped[str] = mapped_column(String(200))
    prefix: Mapped[str] = mapped_column(String(8))
    key_hash: Mapped[str] = mapped_column(String(64))
    created_at: Mapped[datetime] = mapped_column(UTCDateTime, default=utcnow)
    last_used_at: Mapped[datetime | None] = mapped_column(UTCDateTime, nullable=True)
    revoked: Mapped[bool] = mapped_column(default=False)


class APIKeyCreate(BaseModel):
    name: str = Field(min_length=1, max_length=200)


class APIKeyOut(BaseModel):
    model_config = ConfigDict(from_attributes=True)

    id: int
    name: str
    prefix: str
    created_at: datetime
    last_used_at: datetime | None
    revoked: bool


class APIKeyCreated(BaseModel):
    id: int
    name: str
    key: str


def _key_hash(key: str) -> str:
    return hashlib.sha256(key.encode("utf-8")).hexdigest()


def mint(db: Session, name: str) -> tuple[APIKey, str]:
    """Store a new key and return it with its secret, which is never readable again. Caller commits."""
    key = "bk_" + secrets.token_urlsafe(24)
    api_key = APIKey(name=name, prefix=key[:8], key_hash=_key_hash(key))
    db.add(api_key)
    return api_key, key


@router.get("/api-keys", response_model=list[APIKeyOut])
def list_api_keys(db: Session = Depends(get_db)):
    return db.scalars(select(APIKey).order_by(APIKey.id)).all()


@router.post("/api-keys", response_model=APIKeyCreated, status_code=201)
def create_api_key(payload: APIKeyCreate, db: Session = Depends(get_db)):
    api_key, key = mint(db, payload.name)
    db.commit()
    db.refresh(api_key)
    return APIKeyCreated(id=api_key.id, name=api_key.name, key=key)


@router.delete("/api-keys/{key_id}", status_code=204)
def revoke_api_key(key_id: int, db: Session = Depends(get_db)):
    api_key = db.get(APIKey, key_id)
    if api_key is None:
        raise HTTPException(status_code=404, detail="API key not found")
    api_key.revoked = True
    db.commit()


PUBLIC_PATHS = {"/api/status", "/api/healthz"}
PUBLIC_PREFIX = "/api/push/"  # each push URL carries its own secret token


def _needs_key(path: str) -> bool:
    if os.getenv("BEACON_REQUIRE_AUTH", "true").lower() == "false":
        return False
    return path.startswith("/api/") and path not in PUBLIC_PATHS and not path.startswith(PUBLIC_PREFIX)


def _authenticate(key: str) -> str | None:
    """The name of the active key matching this secret, or None."""
    digest = _key_hash(key)
    with SessionLocal() as db:
        candidates = db.scalars(
            select(APIKey).where(APIKey.prefix == key[:8], APIKey.revoked.is_(False))
        ).all()
        api_key = next((c for c in candidates if hmac.compare_digest(c.key_hash, digest)), None)
        if api_key is None:
            return None
        api_key.last_used_at = utcnow()
        db.commit()
        return api_key.name


def install(app):
    @app.middleware("http")
    async def require_api_key(request: Request, call_next):
        if not _needs_key(request.url.path):
            return await call_next(request)

        name = _authenticate(request.headers.get("X-API-Key") or "")
        if name is None:
            return JSONResponse(status_code=401, content={"detail": "missing or invalid API key"})
        request.state.api_key_name = name
        return await call_next(request)
