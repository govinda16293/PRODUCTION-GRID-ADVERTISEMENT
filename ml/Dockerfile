FROM python:3.15-slim
WORKDIR /app
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt
COPY train.py .
RUN mkdir /models && chown 65532:65532 /models
USER 65532:65532
ENTRYPOINT ["python", "train.py", "--out", "/models/model.json"]
